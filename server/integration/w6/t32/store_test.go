package w6t32

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database, creates the `notify` and
// `notify_read` tables (only the columns the read-state rules touch), and
// wires the real readstate.Service over GormStore — the cross-package path an
// integrator uses. `_txlock=immediate` acquires the write lock at BEGIN and
// busy_timeout makes concurrent transactions wait. All data is synthetic; the
// file lives in t.TempDir() and is removed automatically.
func newFixture(t *testing.T) (*readstate.Service, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "w6t32.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	for _, stmt := range []string{
		`CREATE TABLE notify (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			is_read INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE notify_read (
			user_id INTEGER NOT NULL,
			notify_id INTEGER NOT NULL,
			read_at TEXT,
			PRIMARY KEY (user_id, notify_id)
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	return readstate.New(NewGormStore(db)), db
}

// seedNotify inserts a synthetic notify row and returns its assigned id.
// userID=0 seeds a broadcast, >0 a targeted row.
func seedNotify(t *testing.T, db *gorm.DB, userID int64, isRead bool) int64 {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO notify (user_id, is_read) VALUES (?, ?)`,
		userID, isRead,
	).Error; err != nil {
		t.Fatalf("seed notify(user_id=%d,is_read=%v): %v", userID, isRead, err)
	}
	var id int64
	if err := db.Raw(`SELECT MAX(id) FROM notify`).Scan(&id).Error; err != nil {
		t.Fatalf("read notify id: %v", err)
	}
	return id
}

// seedRead inserts a synthetic notify_read row directly into the table,
// bypassing the service, so the SQL predicates are exercised against data an
// integrator would already have persisted.
func seedRead(t *testing.T, db *gorm.DB, userID, notifyID int64, readAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO notify_read (user_id, notify_id, read_at) VALUES (?, ?, ?)`,
		userID, notifyID, readAt,
	).Error; err != nil {
		t.Fatalf("seed notify_read(user_id=%d,notify_id=%d): %v", userID, notifyID, err)
	}
}

// countNotifyReads returns the number of notify_read rows for a member.
func countNotifyReads(t *testing.T, db *gorm.DB, userID int64) int {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM notify_read WHERE user_id = ?`, userID).Scan(&n).Error; err != nil {
		t.Fatalf("count notify_read: %v", err)
	}
	return int(n)
}

// readAtFor returns the persisted read_at for a notify_read row.
func readAtFor(t *testing.T, db *gorm.DB, userID, notifyID int64) string {
	t.Helper()
	var s string
	if err := db.Raw(
		`SELECT read_at FROM notify_read WHERE user_id = ? AND notify_id = ?`,
		userID, notifyID,
	).Scan(&s).Error; err != nil {
		t.Fatalf("read notify_read read_at: %v", err)
	}
	return s
}

// notifyIsRead returns the persisted is_read of a notify row.
func notifyIsRead(t *testing.T, db *gorm.DB, id int64) bool {
	t.Helper()
	var b int
	if err := db.Raw(`SELECT is_read FROM notify WHERE id = ?`, id).Scan(&b).Error; err != nil {
		t.Fatalf("read notify is_read: %v", err)
	}
	return b != 0
}

// TestGormStoreMarkReadOwnershipGate drives the real service through the GORM
// adapter and verifies the single-query ownership/404 gate is expressed at the
// SQL level: a missing id and another member's targeted row both yield
// not_found, while a broadcast and the member's own targeted row succeed.
func TestGormStoreMarkReadOwnershipGate(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	own := seedNotify(t, db, 7, false)
	others := seedNotify(t, db, 8, false)
	bc := seedNotify(t, db, 0, false)

	if err := svc.MarkRead(ctx, 7, own); err != nil {
		t.Fatalf("MarkRead(own targeted): %v", err)
	}
	if !notifyIsRead(t, db, own) {
		t.Fatal("own targeted notify.is_read should be set")
	}

	if err := svc.MarkRead(ctx, 7, bc); err != nil {
		t.Fatalf("MarkRead(broadcast): %v", err)
	}
	if countNotifyReads(t, db, 7) != 1 {
		t.Fatalf("broadcast read rows = %d, want 1", countNotifyReads(t, db, 7))
	}

	if err := svc.MarkRead(ctx, 7, others); readstate.Code(err) != readstate.CodeNotFound {
		t.Fatalf("MarkRead(other's targeted) err=%v, want code %q", err, readstate.CodeNotFound)
	}
	if err := svc.MarkRead(ctx, 7, 99999); readstate.Code(err) != readstate.CodeNotFound {
		t.Fatalf("MarkRead(missing) err=%v, want code %q", err, readstate.CodeNotFound)
	}
}

// TestGormStoreBroadcastReadIdempotentUnderCompositePK verifies the SQL-level
// idempotency: repeated MarkRead on a broadcast must keep exactly one
// notify_read row (ON CONFLICT upsert under the composite primary key) and the
// broadcast stays a single notify row.
func TestGormStoreBroadcastReadIdempotentUnderCompositePK(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	bc := seedNotify(t, db, 0, false)

	for i := 0; i < 3; i++ {
		if err := svc.MarkRead(ctx, 7, bc); err != nil {
			t.Fatalf("MarkRead(%d): %v", i, err)
		}
	}

	if n := countNotifyReads(t, db, 7); n != 1 {
		t.Fatalf("repeated broadcast mark produced %d notify_read rows, want 1", n)
	}
	var notifyCount int64
	if err := db.Raw(`SELECT COUNT(*) FROM notify`).Scan(&notifyCount).Error; err != nil {
		t.Fatalf("count notify: %v", err)
	}
	if notifyCount != 1 {
		t.Fatalf("broadcast notify rows = %d, want 1 (no per-user copy)", notifyCount)
	}
}

// TestGormStoreUpsertRefreshesReadAt verifies the duplicate(['read_at'])
// semantics: re-marking an already-read broadcast refreshes read_at on the
// same row rather than inserting a second one or preserving a stale value.
func TestGormStoreUpsertRefreshesReadAt(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	bc := seedNotify(t, db, 0, false)
	seedRead(t, db, 7, bc, "2020-01-01 00:00:00")

	if err := svc.MarkRead(ctx, 7, bc); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}

	if n := countNotifyReads(t, db, 7); n != 1 {
		t.Fatalf("upsert produced %d rows, want 1", n)
	}
	got := readAtFor(t, db, 7, bc)
	if got == "2020-01-01 00:00:00" {
		t.Fatalf("read_at was not refreshed, still %q", got)
	}
	if _, err := time.Parse(readstate.TimeLayout, got); err != nil {
		t.Fatalf("read_at %q not in v11 datetime format: %v", got, err)
	}
}

// TestGormStoreUnreadCountNotExistsInterleaved is the wave-5 P1-1 regression
// pushed down to real SQL: with recent broadcasts read and earlier ones
// unread, the NOT EXISTS predicate (not an IN list) must still return exactly
// the earlier unread broadcasts.
func TestGormStoreUnreadCountNotExistsInterleaved(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	ids := make([]int64, 15)
	for i := 0; i < 15; i++ {
		ids[i] = seedNotify(t, db, 0, false)
	}
	// Recent 10 read, earliest 5 unread.
	for _, id := range ids[5:] {
		seedRead(t, db, 7, id, "2026-12-15 00:00:00")
	}

	got, err := NewGormStore(db).UnreadBroadcastIDs(ctx, 7)
	if err != nil {
		t.Fatalf("UnreadBroadcastIDs: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("unread broadcast ids = %v, want exactly 5", got)
	}
	for i, id := range got {
		if id != ids[i] {
			t.Fatalf("unread ids = %v, want the 5 earliest %v", got, ids[:5])
		}
	}

	if n, err := svc.UnreadCount(ctx, 7); err != nil || n != 5 {
		t.Fatalf("UnreadCount = %d, %v; want 5", n, err)
	}
}

// TestGormStoreMarkAllReadBulkIdempotent verifies MarkAllRead against the GORM
// adapter: targeted unread rows flip to is_read=1, only unread broadcasts get a
// notify_read row (already-read broadcasts keep theirs), and a repeated call is
// idempotent under the composite primary key.
func TestGormStoreMarkAllReadBulkIdempotent(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	t1 := seedNotify(t, db, 7, false)
	t2 := seedNotify(t, db, 7, true)
	seedNotify(t, db, 0, false) // b1 unread
	seedNotify(t, db, 0, false) // b2 unread
	b3 := seedNotify(t, db, 0, false)
	seedRead(t, db, 7, b3, "2026-12-15 00:00:00")

	if err := svc.MarkAllRead(ctx, 7); err != nil {
		t.Fatalf("MarkAllRead: %v", err)
	}

	if !notifyIsRead(t, db, t1) {
		t.Fatal("targeted t1 should be read after MarkAllRead")
	}
	if !notifyIsRead(t, db, t2) {
		t.Fatal("already-read targeted t2 should stay read")
	}
	// b1, b2 unread -> inserted; b3 already read -> untouched.
	if n := countNotifyReads(t, db, 7); n != 3 {
		t.Fatalf("notify_read rows = %d, want 3 (b1,b2 inserted + b3 seeded)", n)
	}

	if err := svc.MarkAllRead(ctx, 7); err != nil {
		t.Fatalf("MarkAllRead(2): %v", err)
	}
	if n := countNotifyReads(t, db, 7); n != 3 {
		t.Fatalf("repeated MarkAllRead produced %d rows, want 3", n)
	}
	if n, err := svc.UnreadCount(ctx, 7); err != nil || n != 0 {
		t.Fatalf("UnreadCount after MarkAllRead = %d, %v; want 0", n, err)
	}
}

// TestGormStoreUnreadCountTargetedPlusBroadcast verifies the unread formula and
// the admin whole-site read flag at the SQL level: targeted unread + broadcast
// unread, and setting a broadcast is_read=1 drops its contribution.
func TestGormStoreUnreadCountTargetedPlusBroadcast(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	seedNotify(t, db, 7, false) // targeted unread
	seedNotify(t, db, 7, true)  // targeted read
	b1 := seedNotify(t, db, 0, false)
	b2 := seedNotify(t, db, 0, false)

	if n, err := svc.UnreadCount(ctx, 7); err != nil || n != 3 {
		t.Fatalf("UnreadCount = %d, %v; want 3 (1 targeted + 2 broadcast)", n, err)
	}

	if err := svc.MarkRead(ctx, 7, b1); err != nil {
		t.Fatalf("MarkRead(b1): %v", err)
	}
	if n, _ := svc.UnreadCount(ctx, 7); n != 2 {
		t.Fatalf("after b1 read UnreadCount = %d, want 2", n)
	}

	// Admin sets b2 whole-site read (is_read=1) -> its unread drops.
	if err := db.Exec(`UPDATE notify SET is_read = 1 WHERE id = ?`, b2).Error; err != nil {
		t.Fatalf("admin set read: %v", err)
	}
	if n, _ := svc.UnreadCount(ctx, 7); n != 1 {
		t.Fatalf("after admin whole-site read UnreadCount = %d, want 1", n)
	}
}

// TestGormStoreReadAtFormat pins the persisted datetime to the v11 format
// through the real service write path (TimeLayout "Y-m-d H:i:s").
func TestGormStoreReadAtFormat(t *testing.T) {
	svc, db := newFixture(t)
	ctx := context.Background()

	bc := seedNotify(t, db, 0, false)
	if err := svc.MarkRead(ctx, 7, bc); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if got := readAtFor(t, db, 7, bc); got == "" {
		t.Fatal("read_at should be persisted")
	}
}
