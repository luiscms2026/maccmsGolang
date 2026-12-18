package substore

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/unsubscribe"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 migration
// (database/migrations/20260910000010_create_notify_tables.php) push_subscription
// columns and, crucially, the uk_user_endpoint(user_id, endpoint(191)) prefix
// unique index. SQLite has no prefix index, so it is modelled with an
// equivalent expression unique index on (user_id, substr(endpoint, 1, 191));
// both count characters, matching MySQL's utf8mb4 prefix semantics. The
// adapter never AutoMigrates; the schema here is test-owned.
var schemaDDL = []string{
	`CREATE TABLE push_subscription (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		endpoint TEXT NOT NULL DEFAULT '',
		p256dh TEXT NOT NULL DEFAULT '',
		auth TEXT NOT NULL DEFAULT '',
		user_agent TEXT NOT NULL DEFAULT '',
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_user_endpoint ON push_subscription (user_id, substr(endpoint, 1, 191))`,
	`CREATE INDEX idx_user ON push_subscription (user_id)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "substore.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func ctx() context.Context { return context.Background() }

// newStore opens a fresh SQLite-backed GormStore.
func newStore(t *testing.T) (*gorm.DB, *GormStore) {
	t.Helper()
	db := openTestDB(t)
	return db, NewGormStore(db)
}

// setClock pins the store clock to a controllable value for deterministic
// timestamps.
func setClock(s *GormStore, start time.Time) *time.Time {
	now := start
	s.now = func() time.Time { return now }
	return &now
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Row().Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// seedSub inserts one push_subscription row with deterministic timestamps.
func seedSub(t *testing.T, db *gorm.DB, userID int64, endpoint, p, a, ua string) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO push_subscription (user_id, endpoint, p256dh, auth, user_agent, created_at, updated_at) VALUES (?, ?, ?, ?, ?, '2026-12-15 10:00:00', '2026-12-15 10:00:00')",
		userID, endpoint, p, a, ua,
	).Error; err != nil {
		t.Fatalf("seed sub: %v", err)
	}
}

// ——— G03：重放·幂等订阅（仍 1 行且 p256dh 刷新） ———

func TestG03DuplicateSubscriptionSingleRowAndRefresh(t *testing.T) {
	db, store := newStore(t)
	clock := setClock(store, time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	svc := subscription.New(store)
	ep := "https://push.example.com/fcm/send/abc"

	if err := svc.Subscribe(ctx(), 0, ep, "p256dh-1", "auth-1", "ua-1"); err != nil {
		t.Fatalf("first Subscribe: %v", err)
	}
	var id int64
	var created string
	if err := db.Raw("SELECT id, created_at FROM push_subscription").Row().Scan(&id, &created); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if id <= 0 || created == "" {
		t.Fatalf("seed row id/created_at = %d/%q, want set", id, created)
	}

	*clock = clock.Add(time.Hour)
	if err := svc.Subscribe(ctx(), 0, ep, "p256dh-2", "auth-2", "ua-2"); err != nil {
		t.Fatalf("second Subscribe: %v", err)
	}

	if n := countRows(t, db, "push_subscription"); n != 1 {
		t.Fatalf("repeat subscribe produced %d rows, want 1 (no second row)", n)
	}
	var gotID int64
	var p256dh, auth, ua, createdAt, updatedAt string
	if err := db.Raw("SELECT id, p256dh, auth, user_agent, created_at, updated_at FROM push_subscription").Row().
		Scan(&gotID, &p256dh, &auth, &ua, &createdAt, &updatedAt); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if gotID != id || createdAt != created {
		t.Fatalf("id/created_at changed on refresh: %d/%q -> %d/%q, want unchanged", id, created, gotID, createdAt)
	}
	if p256dh != "p256dh-2" || auth != "auth-2" || ua != "ua-2" {
		t.Fatalf("refresh did not update p256dh/auth/user_agent: %q/%q/%q", p256dh, auth, ua)
	}
	if updatedAt == created {
		t.Fatalf("updated_at not advanced on refresh: %q == created_at %q", updatedAt, created)
	}
}

// ——— G06：非 https/回环 endpoint 由入口层拦（本适配器不解析） ———

func TestG06EndpointGateBlocksBeforeWriteAndAdapterDoesNotParse(t *testing.T) {
	db, store := newStore(t)
	svc := subscription.New(store)

	blocked := []string{
		"http://push.example.com/x", // non-https scheme
		"https://127.0.0.1/x",       // loopback v4
		"https://169.254.169.254/x", // link-local metadata
		"https://10.0.0.1/x",        // private v4
		"https://[::1]/x",           // IPv6 loopback
	}
	for _, ep := range blocked {
		err := svc.Subscribe(ctx(), 0, ep, "p", "a", "ua")
		if subscription.Code(err) != subscription.CodePushEndpointBlocked {
			t.Errorf("Subscribe(%q) code = %q, want %q", ep, subscription.Code(err), subscription.CodePushEndpointBlocked)
		}
	}
	if n := countRows(t, db, "push_subscription"); n != 0 {
		t.Fatalf("blocked endpoints wrote %d row(s), want 0 (gate blocks before write)", n)
	}

	// The adapter itself never parses/validates endpoints: a direct Upsert of a
	// non-https endpoint stores the opaque string as-is (the gate is the entry
	// layer's job, not the store's).
	if _, created, err := store.Upsert(ctx(), subscription.Subscription{
		UserID: 0, Endpoint: "http://push.example.com/x", P256DH: "p", Auth: "a", UserAgent: "ua",
	}); err != nil || !created {
		t.Fatalf("direct Upsert (non-https) = (created=%v, err=%v), want (true, nil)", created, err)
	}
	if n := countRows(t, db, "push_subscription"); n != 1 {
		t.Fatalf("after direct Upsert rows = %d, want 1 (adapter stores opaque endpoint)", n)
	}
}

// ——— 退订：精确删除 + 跨用户隔离 ———

func TestUnsubscribeExactDeleteCrossUserIsolation(t *testing.T) {
	db, store := newStore(t)
	ep := "https://push.example/ep/shared"
	seedSub(t, db, 0, ep, "g", "g", "g")
	seedSub(t, db, 7, ep, "m", "m", "m")
	short := "https://push.example/ep/prefix"
	long := "https://push.example/ep/prefix-extra"
	seedSub(t, db, 0, short, "s", "s", "s")
	seedSub(t, db, 0, long, "l", "l", "l")

	usvc := unsubscribe.New(store)
	if err := usvc.Unsubscribe(ctx(), 0, ep); err != nil {
		t.Fatalf("Unsubscribe(guest) err = %v", err)
	}

	// user 7's same-endpoint row must survive (cross-user isolation); short and
	// long rows survive too (only the exact (0, ep) row was deleted).
	var remain []int64
	if err := db.Raw("SELECT user_id FROM push_subscription ORDER BY id").Scan(&remain).Error; err != nil {
		t.Fatal(err)
	}
	if len(remain) != 3 {
		t.Fatalf("remaining rows = %v, want 3 (user 7's ep + short + long)", remain)
	}
	for _, uid := range remain {
		if uid == 0 {
			continue
		}
		if uid != 7 {
			t.Fatalf("unexpected remaining user_id %d", uid)
		}
	}

	// Exact endpoint delete: deleting `short` must not delete `long` (the uk
	// 191-prefix truncation is a storage concern, not a delete concern).
	if n, err := store.Delete(ctx(), 0, short); err != nil || n != 1 {
		t.Fatalf("Delete(short) = (%d, %v), want (1, nil)", n, err)
	}
	var gotLong string
	if err := db.Raw("SELECT endpoint FROM push_subscription WHERE user_id = 0 AND endpoint = ?", long).Row().Scan(&gotLong); err != nil {
		t.Fatalf("long endpoint must survive exact short delete: %v", err)
	}
}

func TestUnsubscribeMissingIsZeroRows(t *testing.T) {
	db, store := newStore(t)
	seedSub(t, db, 0, "https://push.example/ep/1", "p", "a", "ua")

	usvc := unsubscribe.New(store)
	// A missing (user_id, endpoint) is success (204), never an error; the store
	// reports 0 rows deleted and touches nothing.
	if n, err := store.Delete(ctx(), 0, "https://push.example/ep/absent"); err != nil || n != 0 {
		t.Fatalf("Delete(missing) = (%d, %v), want (0, nil)", n, err)
	}
	if err := usvc.Unsubscribe(ctx(), 0, "https://push.example/ep/absent"); err != nil {
		t.Fatalf("Unsubscribe(missing) err = %v, want nil", err)
	}
	if got := countRows(t, db, "push_subscription"); got != 1 {
		t.Fatalf("rows after missing delete = %d, want 1 (untouched)", got)
	}
}

// ——— MAX_PER_USER=10 淘汰最旧 ———

func TestMaxPerUserEvictionOldestFirst(t *testing.T) {
	db, store := newStore(t)
	svc := subscription.New(store)
	for i := 0; i < subscription.MaxPerUser; i++ {
		seedSub(t, db, 7, fmt.Sprintf("https://push.example.com/sub/%d", i), "p", "a", "ua")
	}
	if n := countRows(t, db, "push_subscription"); n != subscription.MaxPerUser {
		t.Fatalf("seed rows = %d, want %d", n, subscription.MaxPerUser)
	}

	if err := svc.Subscribe(ctx(), 7, "https://push.example.com/sub/new", "p", "a", "ua"); err != nil {
		t.Fatalf("11th subscribe: %v", err)
	}

	if n := countRows(t, db, "push_subscription"); n != subscription.MaxPerUser {
		t.Fatalf("after 11 subscribes: %d rows, want %d", n, subscription.MaxPerUser)
	}
	// The oldest (lowest id, sub/0) must be evicted; the new endpoint present.
	var endpoints []string
	if err := db.Raw("SELECT endpoint FROM push_subscription WHERE user_id = 7 ORDER BY id").Scan(&endpoints).Error; err != nil {
		t.Fatalf("list user 7 endpoints: %v", err)
	}
	if len(endpoints) != subscription.MaxPerUser {
		t.Fatalf("user 7 rows = %d, want %d", len(endpoints), subscription.MaxPerUser)
	}
	for _, ep := range endpoints {
		if ep == "https://push.example.com/sub/0" {
			t.Fatalf("oldest subscription (sub/0) not evicted")
		}
	}
	foundNew := false
	for _, ep := range endpoints {
		if ep == "https://push.example.com/sub/new" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatal("new subscription missing after eviction")
	}
}

// ——— 191 前缀唯一键（文档化行为差异） ———

func TestEndpointKey191CollisionSingleRow(t *testing.T) {
	db, store := newStore(t)
	svc := subscription.New(store)
	prefix := "https://push.example.com/" + strings.Repeat("a", 191)
	ep1 := prefix + "1"
	ep2 := prefix + "2"

	if err := svc.Subscribe(ctx(), 0, ep1, "p1", "a1", "ua1"); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := svc.Subscribe(ctx(), 0, ep2, "p2", "a2", "ua2"); err != nil {
		t.Fatalf("second: %v", err)
	}

	if n := countRows(t, db, "push_subscription"); n != 1 {
		t.Fatalf("191-prefix collision produced %d rows, want 1", n)
	}
	var endpoint, p256dh string
	if err := db.Raw("SELECT endpoint, p256dh FROM push_subscription").Row().Scan(&endpoint, &p256dh); err != nil {
		t.Fatal(err)
	}
	if endpoint != ep1 {
		t.Fatalf("endpoint = %q, want original %q (endpoint not in duplicate() update list)", endpoint, ep1)
	}
	if p256dh != "p2" {
		t.Fatalf("collision did not refresh p256dh: %q, want p2", p256dh)
	}
}

// ——— Find 精确匹配 vs Upsert 前缀唯一键 ———

func TestFindExactIndependentOfPrefixKey(t *testing.T) {
	_, store := newStore(t)
	prefix := "https://push.example.com/" + strings.Repeat("a", 191)
	ep1 := prefix + "1"
	ep2 := prefix + "2"

	if _, _, err := store.Upsert(ctx(), subscription.Subscription{UserID: 0, Endpoint: ep1, P256DH: "p1"}); err != nil {
		t.Fatal(err)
	}
	// A second endpoint sharing the 191-prefix collides on the unique key, so
	// the upsert refreshes in place (no new row).
	if _, created, err := store.Upsert(ctx(), subscription.Subscription{UserID: 0, Endpoint: ep2, P256DH: "p2"}); err != nil || created {
		t.Fatalf("prefix-collision Upsert = (created=%v, err=%v), want (false, nil)", created, err)
	}

	// Find is the exact whole-string match, independent of the prefix key:
	// ep2 was never stored (the collision kept ep1), so Find(ep2) misses while
	// Find(ep1) hits.
	if _, ok, err := store.Find(ctx(), 0, ep1); err != nil || !ok {
		t.Fatalf("Find(ep1) = (%v, %v), want found", ok, err)
	}
	if _, ok, err := store.Find(ctx(), 0, ep2); err != nil || ok {
		t.Fatalf("Find(ep2) = (%v, %v), want not found (exact match)", ok, err)
	}
}

// ——— Upsert created 标志与返回行 ———

func TestUpsertCreatedFlagAndReturnedRow(t *testing.T) {
	_, store := newStore(t)
	clock := setClock(store, time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))

	first, created, err := store.Upsert(ctx(), subscription.Subscription{
		UserID: 7, Endpoint: "https://push.example.com/x", P256DH: "p1", Auth: "a1", UserAgent: "ua1",
	})
	if err != nil || !created {
		t.Fatalf("first Upsert = (created=%v, err=%v), want (true, nil)", created, err)
	}
	if first.ID <= 0 || first.Endpoint != "https://push.example.com/x" || first.P256DH != "p1" {
		t.Fatalf("first returned row = %+v, want id>0 endpoint/p256dh set", first)
	}
	if first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Fatalf("first returned row timestamps zero: %+v", first)
	}

	*clock = clock.Add(time.Hour)
	second, created, err := store.Upsert(ctx(), subscription.Subscription{
		UserID: 7, Endpoint: "https://push.example.com/x", P256DH: "p2", Auth: "a2", UserAgent: "ua2",
	})
	if err != nil || created {
		t.Fatalf("second Upsert = (created=%v, err=%v), want (false, nil)", created, err)
	}
	if second.ID != first.ID || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("refresh changed id/created_at: %+v -> %+v", first, second)
	}
	if second.P256DH != "p2" || second.Auth != "a2" || second.UserAgent != "ua2" {
		t.Fatalf("refresh did not update fields: %+v", second)
	}
	if !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("updated_at not advanced: %v -> %v", first.UpdatedAt, second.UpdatedAt)
	}
}

// ——— CountByUser 与 EvictOldest ———

func TestCountByUserAndEvictOldest(t *testing.T) {
	db, store := newStore(t)
	for i := 0; i < 4; i++ {
		seedSub(t, db, 7, fmt.Sprintf("https://push.example.com/sub/%d", i), "p", "a", "ua")
	}
	seedSub(t, db, 8, "https://push.example.com/other", "p", "a", "ua")

	if n, err := store.CountByUser(ctx(), 7); err != nil || n != 4 {
		t.Fatalf("CountByUser(7) = (%d, %v), want (4, nil)", n, err)
	}
	if n, err := store.CountByUser(ctx(), 8); err != nil || n != 1 {
		t.Fatalf("CountByUser(8) = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := store.CountByUser(ctx(), 999); err != nil || n != 0 {
		t.Fatalf("CountByUser(999) = (%d, %v), want (0, nil)", n, err)
	}

	// Evict the 2 oldest (lowest id) of user 7; at most 2 removed, user 8 intact.
	if n, err := store.EvictOldest(ctx(), 7, 2); err != nil || n != 2 {
		t.Fatalf("EvictOldest(7, 2) = (%d, %v), want (2, nil)", n, err)
	}
	if n, err := store.CountByUser(ctx(), 7); err != nil || n != 2 {
		t.Fatalf("CountByUser(7) after evict = (%d, %v), want (2, nil)", n, err)
	}
	if n, err := store.CountByUser(ctx(), 8); err != nil || n != 1 {
		t.Fatalf("CountByUser(8) after evict = (%d, %v), want (1, nil)", n, err)
	}
	// The two surviving user-7 rows are sub/2 and sub/3 (oldest sub/0, sub/1 gone).
	for _, want := range []string{"https://push.example.com/sub/2", "https://push.example.com/sub/3"} {
		var got string
		if err := db.Raw("SELECT endpoint FROM push_subscription WHERE user_id = 7 AND endpoint = ?", want).Row().Scan(&got); err != nil {
			t.Fatalf("surviving row %q missing: %v", want, err)
		}
	}

	// Evict more than present removes at most the remaining rows, no error.
	if n, err := store.EvictOldest(ctx(), 7, 10); err != nil || n != 2 {
		t.Fatalf("EvictOldest(7, 10) = (%d, %v), want (2, nil)", n, err)
	}
	if n, err := store.CountByUser(ctx(), 7); err != nil || n != 0 {
		t.Fatalf("CountByUser(7) after over-evict = (%d, %v), want (0, nil)", n, err)
	}
	// n<=0 is a no-op.
	if n, err := store.EvictOldest(ctx(), 8, 0); err != nil || n != 0 {
		t.Fatalf("EvictOldest(8, 0) = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := store.CountByUser(ctx(), 8); err != nil || n != 1 {
		t.Fatalf("CountByUser(8) after no-op evict = (%d, %v), want (1, nil)", n, err)
	}
}
