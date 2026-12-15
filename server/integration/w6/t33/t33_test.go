package t33

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database, creates the push_subscription
// table + unique index, and returns the read-only service wired to a real
// SQLStore. All data is synthetic; the file lives in t.TempDir() and is
// removed automatically.
func newFixture(t *testing.T) (*subscription.Service, *SQLStore, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t33.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	if err := CreateTable(db); err != nil {
		t.Fatalf("create table: %v", err)
	}
	st := NewSQLStore(db)
	return subscription.New(st), st, db
}

func countAll(t *testing.T, db *gorm.DB) int {
	t.Helper()
	var n int64
	if err := db.Model(&pushSubRow{}).Count(&n).Error; err != nil {
		t.Fatalf("count all: %v", err)
	}
	return int(n)
}

func countForUser(t *testing.T, db *gorm.DB, userID int64) int {
	t.Helper()
	var n int64
	if err := db.Model(&pushSubRow{}).Where("user_id = ?", userID).Count(&n).Error; err != nil {
		t.Fatalf("count user %d: %v", userID, err)
	}
	return int(n)
}

// allRows returns every push_subscription row sorted by id ascending.
func allRows(t *testing.T, db *gorm.DB) []pushSubRow {
	t.Helper()
	var rows []pushSubRow
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("all rows: %v", err)
	}
	return rows
}

// loadRow reads the single row for (userID, endpoint), failing when absent or
// ambiguous.
func loadRow(t *testing.T, db *gorm.DB, userID int64, endpoint string) pushSubRow {
	t.Helper()
	var rows []pushSubRow
	if err := db.Where("user_id = ? AND endpoint = ?", userID, endpoint).Find(&rows).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("load row (%d, %q): got %d rows, want 1", userID, endpoint, len(rows))
	}
	return rows[0]
}

func rowExists(t *testing.T, db *gorm.DB, userID int64, endpoint string) bool {
	t.Helper()
	var n int64
	if err := db.Model(&pushSubRow{}).
		Where("user_id = ? AND endpoint = ?", userID, endpoint).
		Count(&n).Error; err != nil {
		t.Fatalf("row exists: %v", err)
	}
	return n > 0
}

// ——— 跨模块 1：幂等订阅由真实唯一索引强制 ———

// The dedup is enforced by the SQL unique index (ON CONFLICT), not by the
// in-package MemoryStore's in-Go key loop. A repeat subscribe for the same
// (user_id, endpoint) refreshes in place: still one row, id/created_at stable,
// p256dh/auth/user_agent refreshed, updated_at advanced.
func TestSubscribeIdempotentUpsertSQL(t *testing.T) {
	svc, st, db := newFixture(t)
	ctx := context.Background()

	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	now := start
	st.now = func() time.Time { return now }

	ep := "https://push.example.com/fcm/send/abc"
	if err := svc.Subscribe(ctx, 0, ep, "p256dh-1", "auth-1", "ua-1"); err != nil {
		t.Fatalf("first Subscribe: %v", err)
	}
	if got := countAll(t, db); got != 1 {
		t.Fatalf("rows after first subscribe = %d, want 1", got)
	}
	first := loadRow(t, db, 0, ep)

	now = now.Add(time.Hour)
	if err := svc.Subscribe(ctx, 0, ep, "p256dh-2", "auth-2", "ua-2"); err != nil {
		t.Fatalf("second Subscribe: %v", err)
	}
	if got := countAll(t, db); got != 1 {
		t.Fatalf("repeat subscribe produced %d rows, want 1 (no second row)", got)
	}
	second := loadRow(t, db, 0, ep)
	if second.ID != first.ID {
		t.Fatalf("id changed on refresh: %d -> %d, want unchanged", first.ID, second.ID)
	}
	if !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("created_at changed on refresh: %v -> %v, want unchanged", first.CreatedAt, second.CreatedAt)
	}
	if second.P256DH != "p256dh-2" || second.Auth != "auth-2" || second.UserAgent != "ua-2" {
		t.Fatalf("refresh did not update p256dh/auth/user_agent: %+v", second)
	}
	if !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("updated_at not advanced on refresh: %v -> %v", first.UpdatedAt, second.UpdatedAt)
	}
}

// ——— 跨模块 2：191 前缀唯一键由真实索引强制 ———

// Two distinct endpoints sharing their first 191 characters collide on the
// SQL unique index and refresh one row in place; the original endpoint stays
// (endpoint is not in v11's duplicate() update list).
func TestEndpointKey191CollisionSQL(t *testing.T) {
	svc, _, db := newFixture(t)
	ctx := context.Background()

	prefix := "https://push.example.com/" + strings.Repeat("a", subscription.EndpointKeyLen)
	ep1 := prefix + "1"
	ep2 := prefix + "2"

	if err := svc.Subscribe(ctx, 0, ep1, "p1", "a1", "ua1"); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := svc.Subscribe(ctx, 0, ep2, "p2", "a2", "ua2"); err != nil {
		t.Fatalf("second: %v", err)
	}

	if got := countAll(t, db); got != 1 {
		t.Fatalf("191-prefix collision produced %d rows, want 1 (unique index enforced)", got)
	}
	rows := allRows(t, db)
	r := rows[0]
	if r.Endpoint != ep1 {
		t.Fatalf("endpoint = %q, want original %q", r.Endpoint, ep1)
	}
	if r.P256DH != "p2" || r.Auth != "a2" || r.UserAgent != "ua2" {
		t.Fatalf("collision did not refresh p256dh/auth/user_agent: %+v", r)
	}
	if r.EndpointKey != endpointKey191(ep1) {
		t.Fatalf("endpoint_key = %q, want %q", r.EndpointKey, endpointKey191(ep1))
	}
}

// ——— 跨模块 3：会员配额淘汰走真实存储 ———

// The service drives CountByUser + EvictOldest against the real SQL store:
// an 11th distinct member subscription evicts the oldest (lowest id) row.
func TestMaxPerUserEvictionSQL(t *testing.T) {
	svc, _, db := newFixture(t)
	ctx := context.Background()
	const userID = int64(7)

	for i := 0; i < subscription.MaxPerUser; i++ {
		ep := "https://push.example.com/sub/" + strconv.Itoa(i)
		if err := svc.Subscribe(ctx, userID, ep, "p", "a", "ua"); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	if err := svc.Subscribe(ctx, userID, "https://push.example.com/sub/new", "p", "a", "ua"); err != nil {
		t.Fatalf("11th subscribe: %v", err)
	}

	if got := countForUser(t, db, userID); got != subscription.MaxPerUser {
		t.Fatalf("rows after 11 subscribes = %d, want %d", got, subscription.MaxPerUser)
	}
	if rowExists(t, db, userID, "https://push.example.com/sub/0") {
		t.Fatal("oldest subscription (sub/0) was not evicted")
	}
	if !rowExists(t, db, userID, "https://push.example.com/sub/new") {
		t.Fatal("new subscription missing after eviction")
	}
}

// ——— 跨模块 4：精确 Find 与 191 前缀唯一键的分叉 ———

// The service's storeOne decides member-cap eviction with the exact-endpoint
// Find, while the upsert keys on the 191-prefix unique index. When a new
// endpoint shares a prefix with an existing row, the exact Find misses (full
// strings differ), so the oldest row is evicted, but the upsert then collides
// on the prefix key and refreshes the prefix-holder in place instead of
// inserting the new endpoint. The member therefore ends up with one fewer
// subscription (the slot was evicted but no new row was inserted) — a
// faithful reproduction of v11's exact-Find + prefix-key divergence. This is
// the crux of the Store contract and is not exercised by the in-package
// MemoryStore unit tests.
func TestExactFindIndependentOfPrefixKeySQL(t *testing.T) {
	svc, _, db := newFixture(t)
	ctx := context.Background()
	const userID = int64(7)

	prefix := "https://push.example.com/" + strings.Repeat("a", subscription.EndpointKeyLen)
	collideOld := prefix + "OLD"
	for i := 0; i < subscription.MaxPerUser; i++ {
		ep := "https://push.example.com/seed/" + strconv.Itoa(i)
		if i == 4 {
			ep = collideOld // the 5th row (id=5) is the 191-prefix holder
		}
		if err := svc.Subscribe(ctx, userID, ep, "p", "a", "ua"); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	if err := svc.Subscribe(ctx, userID, prefix+"NEW", "p-new", "a-new", "ua-new"); err != nil {
		t.Fatalf("prefix-colliding subscribe: %v", err)
	}

	// One slot was evicted (exact Find missed) and the upsert collided on the
	// prefix key, so no new row was inserted: 10 - 1 = 9.
	if got := countForUser(t, db, userID); got != subscription.MaxPerUser-1 {
		t.Fatalf("rows = %d, want %d", got, subscription.MaxPerUser-1)
	}
	if rowExists(t, db, userID, "https://push.example.com/seed/0") {
		t.Fatal("oldest (seed/0) should have been evicted")
	}
	if rowExists(t, db, userID, prefix+"NEW") {
		t.Fatal("prefix-NEW must not be a separate row: the upsert collided on the prefix key")
	}
	// The prefix holder (id=5) still carries its ORIGINAL endpoint, refreshed
	// with the new keys.
	row := loadRow(t, db, userID, collideOld)
	if row.P256DH != "p-new" || row.Auth != "a-new" || row.UserAgent != "ua-new" {
		t.Fatalf("prefix holder not refreshed: %+v", row)
	}
	if row.Endpoint != collideOld {
		t.Fatalf("prefix holder endpoint = %q, want original %q", row.Endpoint, collideOld)
	}
}

// ——— 跨模块 5：公开错误契约与写入前置门禁 ———

// From a foreign package, a blocked endpoint returns the exported error and
// code, and the no-network gate runs before any SQL write.
func TestBlockedEndpointRejectedBeforeWrite(t *testing.T) {
	svc, _, db := newFixture(t)
	ctx := context.Background()

	err := svc.Subscribe(ctx, 0, "https://127.0.0.1/x", "p", "a", "ua")
	if err == nil {
		t.Fatal("blocked endpoint must fail")
	}
	if !errors.Is(err, subscription.ErrPushEndpointBlocked) {
		t.Fatalf("err = %v, want ErrPushEndpointBlocked", err)
	}
	if got := subscription.Code(err); got != subscription.CodePushEndpointBlocked {
		t.Fatalf("Code(err) = %q, want %q", got, subscription.CodePushEndpointBlocked)
	}
	if got := countAll(t, db); got != 0 {
		t.Fatalf("blocked endpoint wrote %d rows, want 0", got)
	}
}
