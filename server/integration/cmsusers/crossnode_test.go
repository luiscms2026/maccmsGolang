package cmsusers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/redis/go-redis/v9"
	"github.com/songzhibin97/gkit/cache/local_cache"
	"gorm.io/gorm"
)

// crossNodeFixture models two independent admin-service nodes that share the
// same production-like backends — one Valkey (the reverse token index,
// auth:admin:idx:<id>) and one database (sys_users + jwt_blacklists) — while
// each node keeps its own process-local revocation cache (mirroring a
// two-process deployment where global.BlackCache does not span processes).
type crossNodeFixture struct {
	rdb          *redis.Client
	dbA, dbB     *gorm.DB
	nodeA, nodeB *Users
	indexA       *identity.RedisIndex
	indexB       *identity.RedisIndex
	cacheA       *identity.BlackCache
	cacheB       *identity.BlackCache
}

// newCrossNodeFixture builds the two-node setup. It needs an independent
// synthetic Valkey/Redis instance via VALKEY_ADDR=host:port (DB 15, flushed at
// start for isolation); it skips when unset and fails when unreachable.
func newCrossNodeFixture(t *testing.T) *crossNodeFixture {
	t.Helper()
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR 未设置；需指向独立合成 Valkey/Redis 实例才能跑跨节点断言")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	dsn := filepath.Join(t.TempDir(), "cmsusers-crossnode.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	dbA := openCMSUsersDB(t, dsn)
	createCMSUsersSchema(t, dbA)
	dbB := openCMSUsersDB(t, dsn)

	indexA := identity.NewRedisIndex(rdb)
	indexB := identity.NewRedisIndex(rdb)
	cacheA := identity.NewBlackCache(local_cache.NewCache())
	cacheB := identity.NewBlackCache(local_cache.NewCache())

	return &crossNodeFixture{
		rdb:    rdb,
		dbA:    dbA,
		dbB:    dbB,
		nodeA:  New(dbA, indexA, cacheA),
		nodeB:  New(dbB, indexB, cacheB),
		indexA: indexA,
		indexB: indexB,
		cacheA: cacheA,
		cacheB: cacheB,
	}
}

// seedCrossUser inserts a synthetic sys_users row through the given handle.
func seedCrossUser(t *testing.T, db *gorm.DB, username, password string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, utils.BcryptHash(password), enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

// hashOf reads the current bcrypt hash for a user through the given handle.
func hashOf(t *testing.T, db *gorm.DB, id uint) string {
	t.Helper()
	var pwd string
	if err := db.Raw(`SELECT password FROM sys_users WHERE id = ?`, id).Scan(&pwd).Error; err != nil {
		t.Fatalf("read hash: %v", err)
	}
	return pwd
}

// testD01G02CrossNodeChangePasswordInvalidatesToken is the cross-node slice of
// 01-admin G2 (token 失效链): node A changes the password, which invalidates
// every issued token via the shared Valkey reverse index + shared DB blacklist;
// node B, with an independent process cache, must observe the old token as
// revoked and both nodes must see an empty reverse index.
func testD01G02CrossNodeChangePasswordInvalidatesToken(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()
	uid := seedCrossUser(t, f.dbA, "admin", "old-secret", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	// 节点 A 登录签发 token，写入共享 Valkey 反向索引。
	if err := f.nodeA.RecordIssuedToken(ctx, uid, "cross-node-token", time.Hour); err != nil {
		t.Fatalf("节点 A 登记 token: %v", err)
	}

	// 节点 B 经共享 Valkey 索引看到该 token（跨节点一致）。
	members, err := f.indexB.Members(ctx, uid)
	if err != nil {
		t.Fatalf("节点 B 读反向索引: %v", err)
	}
	if len(members) != 1 || members[0] != "cross-node-token" {
		t.Fatalf("节点 B 应看到共享索引中的 token，实际 %v", members)
	}

	// 节点 A 改密 → 全量失效（黑名单入共享库 + 清空共享索引）。
	if err := f.nodeA.ChangePassword(ctx, uid, "old-secret", "new-secret"); err != nil {
		t.Fatalf("节点 A 改密: %v", err)
	}

	// 验收 1：节点 B（独立进程缓存）IsTokenRevoked 必须为 true（经共享库黑名单回查）。
	revoked, err := f.nodeB.IsTokenRevoked(ctx, "cross-node-token")
	if err != nil {
		t.Fatalf("节点 B IsTokenRevoked: %v", err)
	}
	if !revoked {
		t.Errorf("节点 A 改密后节点 B 应判定旧 token 已撤销")
	}
	if !f.cacheB.Get("cross-node-token") {
		t.Errorf("节点 B 命中共享库黑名单后应回填自身进程缓存")
	}

	// 验收 2：两节点反向索引均为空。
	for name, index := range map[string]*identity.RedisIndex{"A": f.indexA, "B": f.indexB} {
		members, err := index.Members(ctx, uid)
		if err != nil {
			t.Fatalf("节点 %s 失效后读索引: %v", name, err)
		}
		if len(members) != 0 {
			t.Errorf("节点 %s 反向索引未清空，残留 %v", name, members)
		}
	}

	// 验收 3：密码真正轮换（旧口令失败、新口令通过），经节点 B 的共享库读取。
	hash := hashOf(t, f.dbB, uid)
	if utils.BcryptCheck("old-secret", hash) {
		t.Errorf("旧密码改密后仍可校验通过")
	}
	if !utils.BcryptCheck("new-secret", hash) {
		t.Errorf("新密码未能校验通过")
	}
}

// testD01N02CrossNodeDisableRejectsIdentity is the cross-node slice of 01-admin
// C (禁用后旧身份拒绝): node A disables a non-last super-admin; node B, with
// its own DB connection and process cache, must refuse the disabled admin's
// identity immediately (CheckEnabled re-reads enable) while NOT proactively
// blacklisting the already-issued token (v11「禁用不需主动失效 token」).
func testD01N02CrossNodeDisableRejectsIdentity(t *testing.T) {
	f := newCrossNodeFixture(t)
	ctx := context.Background()
	a := seedCrossUser(t, f.dbA, "super-a", "a-secret", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)
	b := seedCrossUser(t, f.dbA, "super-b", "b-secret", superadmin.EnableNormal, superadmin.SuperAdminAuthorityID)

	// 节点 A 为 B 签发旧身份 token（写入共享反向索引）。
	if err := f.nodeA.RecordIssuedToken(ctx, b, "token-b", time.Hour); err != nil {
		t.Fatalf("节点 A 登记 token-b: %v", err)
	}

	// 节点 A 禁用 B（非末位超管，守卫放行）。
	if err := f.nodeA.Disable(ctx, b); err != nil {
		t.Fatalf("节点 A Disable(B): %v", err)
	}

	// 验收 1：节点 B 独立连接现查共享库，禁用后立即拒绝旧身份。
	if err := f.nodeB.CheckEnabled(ctx, b); !errors.Is(err, identity.ErrAdminDisabled) {
		t.Errorf("节点 A 禁用后节点 B CheckEnabled(B) = %v, want ErrAdminDisabled", err)
	}

	// 验收 2：禁用不主动撤销 token，但身份门禁已拒绝。
	revoked, err := f.nodeB.IsTokenRevoked(ctx, "token-b")
	if err != nil {
		t.Fatalf("节点 B IsTokenRevoked(token-b): %v", err)
	}
	if revoked {
		t.Errorf("禁用不应主动把旧 token 写入黑名单")
	}

	// 验收 3：幸存超管 A 在节点 B 仍有效；启用超管数经节点 B 计数为 1。
	if err := f.nodeB.CheckEnabled(ctx, a); err != nil {
		t.Errorf("节点 B CheckEnabled(A) = %v, want nil", err)
	}
	if n, err := f.nodeB.CountEnabledSuperAdmins(ctx); err != nil || n != 1 {
		t.Fatalf("节点 B CountEnabledSuperAdmins() = %d, %v; want 1", n, err)
	}
}
