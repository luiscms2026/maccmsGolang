package t55

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/unsubscribe"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture wires the real subscription and unsubscribe services to one shared
// push_subscription table through the single Store adapter, exactly as the
// integrator must.
type fixture struct {
	db        *gorm.DB
	subscribe *subscription.Service
	unsub     *unsubscribe.Service
}

// newFixture opens a temp-file SQLite database with the push_subscription
// column shape and the (user_id, endpoint(191)) unique index. endpoint_key is
// a STORED generated column so the prefix truncation and dedup live in the
// database, matching MySQL's uk_user_endpoint(user_id, endpoint(191)). All data
// is synthetic; the file lives in t.TempDir() and is removed automatically.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t55.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	// push_subscription shape from 20260910000010_create_notify_tables.php:48.
	// endpoint_key is the generated 191-character prefix backing the unique
	// index; the adapter reads it only, never writes it.
	stmts := []string{
		`CREATE TABLE push_subscription (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			endpoint TEXT NOT NULL,
			endpoint_key TEXT GENERATED ALWAYS AS (substr(endpoint, 1, 191)) STORED,
			p256dh TEXT NOT NULL DEFAULT '',
			auth TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			UNIQUE (user_id, endpoint_key)
		)`,
		`CREATE INDEX idx_user ON push_subscription (user_id)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}

	store := NewStore(db)
	return &fixture{
		db:        db,
		subscribe: subscription.New(store),
		unsub:     unsubscribe.New(store),
	}
}

// countRows returns the number of push_subscription rows.
func (f *fixture) countRows(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := f.db.Model(&pushSubscription{}).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

// onlyRow loads the single push_subscription row, failing when the table does
// not contain exactly one row.
func (f *fixture) onlyRow(t *testing.T) pushSubscription {
	t.Helper()
	var rows []pushSubscription
	if err := f.db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("load rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("row count = %d, want exactly 1 (rows=%v)", len(rows), rows)
	}
	return rows[0]
}

// TestD12 is the D12 domain entry for the unsubscribe cross-module slice. It
// composes subscribe + unsubscribe over one shared table, pinning the
// cross-module behaviors the unit slices cannot see alone: a member row is
// actually removed, repeat unsubscribe is a no-op, users are isolated, and the
// exact-match delete stays exact under the 191-prefix unique key.
func TestD12(t *testing.T) {
	t.Run("unsubscribe_member_row_removed", testUnsubscribeMemberRowRemoved)
	t.Run("unsubscribe_idempotent_across_subscribe", testUnsubscribeIdempotentAcrossSubscribe)
	t.Run("unsubscribe_isolated_across_users", testUnsubscribeIsolatedAcrossUsers)
	t.Run("unsubscribe_exact_match_under_191_prefix_key", testUnsubscribeExactMatchUnder191PrefixKey)
}

// testUnsubscribeMemberRowRemoved verifies the positive member path the unit
// slice leaves to integration: a member (user_id>0) subscription created by
// subscription.Service is removed by unsubscribe.Service via the exact
// (user_id, endpoint) delete.
func testUnsubscribeMemberRowRemoved(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ep := "https://push.example.com/member/ep/1"

	if err := f.subscribe.Subscribe(ctx, 7, ep, "p256dh-7", "auth-7", "ua-7"); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := f.unsub.Unsubscribe(ctx, 7, ep); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	if n := f.countRows(t); n != 0 {
		t.Fatalf("rows after unsubscribe = %d, want 0", n)
	}
}

// testUnsubscribeIdempotentAcrossSubscribe verifies idempotency end to end:
// unsubscribe twice on the same subscribed row is success both times, and the
// second call is a true no-op (still zero rows, no error).
func testUnsubscribeIdempotentAcrossSubscribe(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ep := "https://push.example.com/member/ep/2"

	if err := f.subscribe.Subscribe(ctx, 7, ep, "p256dh-7", "auth-7", "ua-7"); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := f.unsub.Unsubscribe(ctx, 7, ep); err != nil {
		t.Fatalf("first Unsubscribe: %v", err)
	}
	if err := f.unsub.Unsubscribe(ctx, 7, ep); err != nil {
		t.Fatalf("second Unsubscribe: %v", err)
	}
	if n := f.countRows(t); n != 0 {
		t.Fatalf("rows after two unsubscribes = %d, want 0", n)
	}
}

// testUnsubscribeIsolatedAcrossUsers verifies the positive member-to-member
// isolation the unit slice leaves to integration: two members holding the same
// endpoint string are distinct rows, and one member's unsubscribe removes only
// their own row.
func testUnsubscribeIsolatedAcrossUsers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ep := "https://push.example.com/shared/ep"

	if err := f.subscribe.Subscribe(ctx, 7, ep, "p256dh-7", "auth-7", "ua-7"); err != nil {
		t.Fatalf("Subscribe user 7: %v", err)
	}
	if err := f.subscribe.Subscribe(ctx, 8, ep, "p256dh-8", "auth-8", "ua-8"); err != nil {
		t.Fatalf("Subscribe user 8: %v", err)
	}

	if err := f.unsub.Unsubscribe(ctx, 7, ep); err != nil {
		t.Fatalf("Unsubscribe user 7: %v", err)
	}

	row := f.onlyRow(t)
	if row.UserID != 8 || row.Endpoint != ep || row.P256DH != "p256dh-8" {
		t.Fatalf("remaining row = %+v, want user 8's subscription untouched", row)
	}
}

// testUnsubscribeExactMatchUnder191PrefixKey verifies the documented v11
// boundary where the two store contracts differ: subscription.Upsert dedups on
// the (user_id, endpoint(191)) prefix key (so two endpoints sharing their first
// 191 characters collapse to one row, the first endpoint winning and the
// second refreshing p256dh in place), while unsubscribe.Delete matches the full
// endpoint string. Unsubscribing the non-stored (second) endpoint therefore
// deletes nothing and still succeeds; unsubscribing the stored (first) endpoint
// removes the row.
func testUnsubscribeExactMatchUnder191PrefixKey(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// Both endpoints share their first 191 characters and differ only in the
	// trailing suffix, so they collide on uk_user_endpoint(user_id,
	// endpoint(191)).
	shared := "https://push.example.com/ep/" + strings.Repeat("x", 200)
	epA := shared + "-A"
	epB := shared + "-B"
	if len(epA) <= subscription.EndpointKeyLen || len(epB) <= subscription.EndpointKeyLen {
		t.Fatalf("endpoints too short for 191-prefix collision (lenA=%d lenB=%d)", len(epA), len(epB))
	}

	if err := f.subscribe.Subscribe(ctx, 7, epA, "p256dh-A", "auth-A", "ua-A"); err != nil {
		t.Fatalf("Subscribe epA: %v", err)
	}
	if err := f.subscribe.Subscribe(ctx, 7, epB, "p256dh-B", "auth-B", "ua-B"); err != nil {
		t.Fatalf("Subscribe epB: %v", err)
	}

	// One row: the first endpoint wins, the second only refreshed p256dh.
	row := f.onlyRow(t)
	if row.Endpoint != epA || row.P256DH != "p256dh-B" || row.Auth != "auth-B" {
		t.Fatalf("stored row = %+v, want endpoint=epA with p256dh/auth refreshed from epB", row)
	}

	// Deleting the non-stored endpoint is a successful miss (idempotent), not
	// an error, and must not touch the stored row.
	if err := f.unsub.Unsubscribe(ctx, 7, epB); err != nil {
		t.Fatalf("Unsubscribe(epB) = %v, want nil (miss is success)", err)
	}
	row = f.onlyRow(t)
	if row.Endpoint != epA {
		t.Fatalf("row after Unsubscribe(epB) = %+v, want epA still stored", row)
	}

	// Deleting the stored endpoint removes the row.
	if err := f.unsub.Unsubscribe(ctx, 7, epA); err != nil {
		t.Fatalf("Unsubscribe(epA) = %v, want nil", err)
	}
	if n := f.countRows(t); n != 0 {
		t.Fatalf("rows after Unsubscribe(epA) = %d, want 0", n)
	}
}
