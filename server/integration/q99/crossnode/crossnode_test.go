package crossnode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/configpublish"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Environment gate. VALKEY_ADDR must point at a standalone synthetic Valkey
// instance (the same convention as integration/cmsusers/crossnode_test.go):
// unset → skip (the no-infra unit run); set but unreachable → fail (a
// mis-configured run must never masquerade as a pass). The run uses a dedicated
// Valkey logical DB, flushed at the start, so it is self-contained.
const (
	envValkeyAddr  = "VALKEY_ADDR"
	valkeyTestDB   = 14
	valkeyFlushMsg = "VALKEY_ADDR not set; needs a standalone synthetic Valkey instance"
)

// pageCacheTTL is a synthetic page-cache TTL used for the hot-page seeds.
const pageCacheTTL = time.Minute

// testDefinition builds the minimal synthetic config scope whitelist the
// settings.Service needs for the publish contract exercised here. Field shapes
// are synthetic; only the scope names and keys configpublish.AfterWrite reacts
// to (template.active, lang.default, comment) matter.
func testDefinition() *settings.Definition {
	return settings.NewDefinition(
		settings.NewScope("lang",
			settings.Field{Name: "default", Type: settings.TypeString, MaxLen: 20},
		),
		settings.NewScope("template",
			settings.Field{Name: "active", Type: settings.TypeString, MaxLen: 64},
			settings.Field{Name: "mobile_active", Type: settings.TypeString, MaxLen: 64},
			settings.Field{Name: "html_dir", Type: settings.TypeString, MaxLen: 64},
		),
		settings.NewScope("comment",
			settings.Field{Name: "enabled", Type: settings.TypeBool},
		),
	)
}

// valkeyCache is the test-local Valkey-backed configpublish.Cache: the
// per-domain version counter lives in the shared Valkey as an INCR key, and
// InvalidateTag delegates to the real cachestore Valkey adapter. Both nodes
// share one Valkey, so a BumpDomain on node A is observable as an advanced
// BumpSeq on node B. The failDomain hook simulates "Valkey 挂起" for the
// version counter (the same reversible failure configpublish.MemoryCache's
// FailBumpDomain models).
type valkeyCache struct {
	rdb       *redis.Client
	pageCache *cachestore.Service
	keyPrefix string

	mu       sync.Mutex
	failBump map[string]error
}

// newValkeyCache builds a Valkey-backed configpublish.Cache over the shared
// client, delegating InvalidateTag to the given page-cache service.
func newValkeyCache(rdb *redis.Client, pageCache *cachestore.Service) *valkeyCache {
	return &valkeyCache{
		rdb:       rdb,
		pageCache: pageCache,
		keyPrefix: "cmsgo:crossnode:domainver:",
		failBump:  map[string]error{},
	}
}

// failDomain makes BumpDomain return err for domain without touching Valkey,
// simulating the version counter being unavailable (Valkey down).
func (c *valkeyCache) failDomain(domain string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failBump[domain] = err
}

// BumpSeq implements configpublish.Cache: it reads the domain version counter
// from the shared Valkey (0 when absent).
func (c *valkeyCache) BumpSeq(ctx context.Context, domain string) (int64, error) {
	n, err := c.rdb.Get(ctx, c.keyPrefix+domain).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return n, err
}

// BumpDomain implements configpublish.Cache: it atomically increments the
// domain version counter in the shared Valkey (or fails the injected error
// before any write, so a failure never half-advances the counter).
func (c *valkeyCache) BumpDomain(ctx context.Context, domain string) error {
	c.mu.Lock()
	if err, ok := c.failBump[domain]; ok {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	return c.rdb.Incr(ctx, c.keyPrefix+domain).Err()
}

// InvalidateTag implements configpublish.Cache: it delegates to the real
// cachestore Valkey adapter, so page-cache keys registered under the tag are
// deleted in the shared Valkey.
func (c *valkeyCache) InvalidateTag(ctx context.Context, tag string) (int, error) {
	return c.pageCache.InvalidateTag(ctx, tag)
}

// node is one independent node: its own settings.Service over the shared SQLite
// config table and its own configpublish.Cache over the shared Valkey. The two
// nodes converge because both backends are shared.
type node struct {
	svc   *settings.Service
	cache *valkeyCache
	page  *cachestore.Service
}

// publish mirrors the (not yet wired) production path: commit the scope write
// through settings.Service.Update, then apply the configpublish side effects.
func (n *node) publish(ctx context.Context, scope string, patch map[string]any, defaultDomains []string) error {
	if _, err := n.svc.Update(ctx, scope, patch); err != nil {
		return err
	}
	return configpublish.AfterWrite(ctx, n.cache, configpublish.Event{
		Scope:              scope,
		ChangedKeys:        patchKeys(patch),
		DefaultSiteDomains: defaultDomains,
	})
}

// patchKeys returns the patch keys in a deterministic order.
func patchKeys(patch map[string]any) []string {
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// crossNodeFixture models two independent nodes sharing one SQLite config
// database and one Valkey instance.
type crossNodeFixture struct {
	rdb      *redis.Client
	dbA, dbB *gorm.DB
	nodeA    *node
	nodeB    *node
}

// openCrossNodeDB opens a temp-file SQLite DB handle. `_txlock=immediate`
// acquires the write lock at BEGIN and busy_timeout makes concurrent
// transactions wait (the cmsusers convention).
func openCrossNodeDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	return db
}

// newCrossNodeFixture builds the two-node setup, gated by VALKEY_ADDR. The
// Valkey logical DB is flushed at the start for isolation; the config table is
// created once via GORM AutoMigrate of settings.ConfigRow and shared by both
// handles.
func newCrossNodeFixture(t *testing.T) *crossNodeFixture {
	t.Helper()
	addr := os.Getenv(envValkeyAddr)
	if addr == "" {
		t.Skip(valkeyFlushMsg)
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: valkeyTestDB})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	dsn := filepath.Join(t.TempDir(), "crossnode-config.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	dbA := openCrossNodeDB(t, dsn)
	if err := dbA.AutoMigrate(&settings.ConfigRow{}); err != nil {
		t.Fatalf("automigrate config table: %v", err)
	}
	dbB := openCrossNodeDB(t, dsn)

	def := testDefinition()
	pageA := cachestore.NewRedis(rdb, cachestore.Config{Enabled: true})
	pageB := cachestore.NewRedis(rdb, cachestore.Config{Enabled: true})

	return &crossNodeFixture{
		rdb:   rdb,
		dbA:   dbA,
		dbB:   dbB,
		nodeA: &node{svc: settings.New(def, settings.NewConfigStore(dbA)), cache: newValkeyCache(rdb, pageA), page: pageA},
		nodeB: &node{svc: settings.New(def, settings.NewConfigStore(dbB)), cache: newValkeyCache(rdb, pageB), page: pageB},
	}
}

// TestD01 is the D01 domain entry owned by this integration slice. It runs the
// config-publish cross-node acceptance under stable sub-test names so
// `go test -run '^TestD01$'` genuinely RUNs and PASSes them.
func TestD01(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("config_domain_version_converges_across_nodes", testConfigDomainVersionConverges)
		t.Run("lang_default_bumps_type_domain", testLangDefaultBumpsTypeDomain)
		t.Run("page_cache_tag_invalidation_converges", testPageCacheTagInvalidationConverges)
		t.Run("template_switch_converges_version_and_value", testTemplateSwitchConvergesVersionAndValue)
	})
	t.Run("G06_negative", func(t *testing.T) {
		t.Run("valkey_down_afterwrite_errors_no_half_update", testValkeyDownNoHalfUpdate)
	})
}

// testConfigDomainVersionConverges covers the core of G06「config 域版本 +1」:
// node A publishes a config scope, which advances the shared `config` domain
// version; node B's next read observes the advanced version, and node B also
// reads the persisted value through its own service over the shared SQLite.
func testConfigDomainVersionConverges(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()

	v0, err := f.nodeB.cache.BumpSeq(ctx, configpublish.DomainConfig)
	if err != nil {
		t.Fatalf("节点 B 读初始 config 版本: %v", err)
	}

	if err := f.nodeA.publish(ctx, "lang", map[string]any{"default": "en"}, nil); err != nil {
		t.Fatalf("节点 A 发布 lang: %v", err)
	}

	v1, err := f.nodeB.cache.BumpSeq(ctx, configpublish.DomainConfig)
	if err != nil {
		t.Fatalf("节点 B 读发布后 config 版本: %v", err)
	}
	if v1 != v0+1 {
		t.Fatalf("config 域版本 = %d, want %d", v1, v0+1)
	}

	// 节点 B 经共享 SQLite 读到新版配置值。
	got, err := f.nodeB.svc.Get(ctx, "lang")
	if err != nil {
		t.Fatalf("节点 B 读 lang: %v", err)
	}
	if got["default"] != "en" {
		t.Fatalf("节点 B lang.default = %v, want en", got["default"])
	}
}

// testLangDefaultBumpsTypeDomain covers G06「lang 改 default → type 域失效」:
// publishing lang.default advances the `type` domain version (and only that
// extra domain), observable from the other node.
func testLangDefaultBumpsTypeDomain(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()

	if err := f.nodeA.publish(ctx, "lang", map[string]any{"default": "zh-Hans"}, nil); err != nil {
		t.Fatalf("节点 A 发布 lang.default: %v", err)
	}

	typeV, err := f.nodeB.cache.BumpSeq(ctx, configpublish.DomainType)
	if err != nil {
		t.Fatalf("节点 B 读 type 版本: %v", err)
	}
	if typeV != 1 {
		t.Fatalf("type 域版本 = %d, want 1", typeV)
	}
}

// testPageCacheTagInvalidationConverges covers G06「template.active 整域失效默认
// 站点页面缓存」: node B caches a hot page under the domain:<d> tag; node A
// publishes template.active; node B's next read is a miss (evicted).
func testPageCacheTagInvalidationConverges(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()

	domain := "example.test"
	tag := configpublish.DomainTag(domain)
	pageKey := "cmsai:page:example.test|zh-Hans|/|index|auth0|tpl1"

	// 节点 B 缓存一页热页（注册到 domain:<d> tag）。
	if err := f.nodeB.page.Put(ctx, pageKey, "old-page", []string{tag}, pageCacheTTL, false); err != nil {
		t.Fatalf("节点 B 写热页: %v", err)
	}
	if v, hit, err := f.nodeB.page.Get(ctx, pageKey); err != nil || !hit || v != "old-page" {
		t.Fatalf("节点 B 首次读热页 = %q hit=%v err=%v, want hit", v, hit, err)
	}

	// 节点 A 切模板（template.active）→ AfterWrite 失效 domain:<d> tag。
	if err := f.nodeA.publish(ctx, "template", map[string]any{"active": "kanju"}, []string{domain}); err != nil {
		t.Fatalf("节点 A 发布 template.active: %v", err)
	}

	// 节点 B 下一请求命中被逐出（miss）。
	if v, hit, err := f.nodeB.page.Get(ctx, pageKey); err != nil {
		t.Fatalf("节点 B 失效后读热页: %v", err)
	} else if hit {
		t.Fatalf("节点 B 热页仍命中 %q, want miss (已被逐出)", v)
	}
}

// testTemplateSwitchConvergesVersionAndValue covers「切模板后另一节点取同一版本」:
// node A switches template; both nodes read the same advanced `config` domain
// version, and node B reads the new template value through the shared SQLite.
func testTemplateSwitchConvergesVersionAndValue(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()

	if err := f.nodeA.publish(ctx, "template", map[string]any{"active": "lulu"}, []string{"example.test"}); err != nil {
		t.Fatalf("节点 A 切模板: %v", err)
	}

	vA, err := f.nodeA.cache.BumpSeq(ctx, configpublish.DomainConfig)
	if err != nil {
		t.Fatalf("节点 A 读 config 版本: %v", err)
	}
	vB, err := f.nodeB.cache.BumpSeq(ctx, configpublish.DomainConfig)
	if err != nil {
		t.Fatalf("节点 B 读 config 版本: %v", err)
	}
	if vA != vB {
		t.Fatalf("两节点 config 版本不一致: A=%d B=%d", vA, vB)
	}

	got, err := f.nodeB.svc.Get(ctx, "template")
	if err != nil {
		t.Fatalf("节点 B 读 template: %v", err)
	}
	if got["active"] != "lulu" {
		t.Fatalf("节点 B template.active = %v, want lulu", got["active"])
	}
}

// testValkeyDownNoHalfUpdate is the G06 反例: when the version counter is
// unavailable (Valkey 挂起), AfterWrite returns the joined error and the shared
// `config` domain version stays unchanged — the counter is never half-advanced.
func testValkeyDownNoHalfUpdate(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()

	v0, err := f.nodeB.cache.BumpSeq(ctx, configpublish.DomainConfig)
	if err != nil {
		t.Fatalf("节点 B 读初始 config 版本: %v", err)
	}

	hangErr := errors.New("valkey: connection timeout")
	f.nodeA.cache.failDomain(configpublish.DomainConfig, hangErr)

	err = f.nodeA.publish(ctx, "comment", map[string]any{"enabled": true}, nil)
	if err == nil {
		t.Fatalf("AfterWrite err = nil, want non-nil (Valkey 挂起)")
	}
	if !errors.Is(err, hangErr) {
		t.Fatalf("AfterWrite err = %v, want %v", err, hangErr)
	}

	v1, err := f.nodeB.cache.BumpSeq(ctx, configpublish.DomainConfig)
	if err != nil {
		t.Fatalf("节点 B 读失败后 config 版本: %v", err)
	}
	if v1 != v0 {
		t.Fatalf("config 版本推进为 %d, want 不变 %d（不半更新）", v1, v0)
	}
}
