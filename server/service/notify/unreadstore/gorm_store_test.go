package unreadstore

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/adminunread"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 column shapes this adapter touches:
//
//   - admin_unread_cursor: composite PK (admin_id, kind), last_id NOT NULL
//     DEFAULT 0, last_read_at/updated_at nullable datetime.
//   - comment: id PK + created_at (the D11 social source).
//   - gbook: id PK + rid (the D11 social source; rid=0 → gbook, rid>0 → report).
//   - vod_play_fail: id PK + last_fail_at (the D02 vod source, judged by time).
//
// The adapter does NOT own any of this schema (migrations do); these tables are
// only the regression fixtures. datetime columns are TEXT so the fixed-width
// literal sorts lexicographically, matching the TimeLayout string comparison.
var schemaDDL = []string{
	`CREATE TABLE admin_unread_cursor (
		admin_id INTEGER NOT NULL,
		kind VARCHAR(16) NOT NULL,
		last_id INTEGER NOT NULL DEFAULT 0,
		last_read_at TEXT NULL,
		updated_at TEXT NULL,
		PRIMARY KEY (admin_id, kind)
	)`,
	`CREATE TABLE comment (
		id INTEGER PRIMARY KEY,
		created_at TEXT NULL
	)`,
	`CREATE TABLE gbook (
		id INTEGER PRIMARY KEY,
		rid INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NULL
	)`,
	`CREATE TABLE vod_play_fail (
		id INTEGER PRIMARY KEY,
		last_fail_at TEXT NULL
	)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so the concurrent
// first-touch race genuinely overlaps the INSERT OR IGNORE.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "unread.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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

func mustExec(t *testing.T, db *gorm.DB, stmt string, args ...any) {
	t.Helper()
	if err := db.Exec(stmt, args...).Error; err != nil {
		t.Fatalf("exec %q: %v", stmt, err)
	}
}

func seedComment(t *testing.T, db *gorm.DB, id int64, createdAt string) {
	t.Helper()
	mustExec(t, db, "INSERT INTO comment (id, created_at) VALUES (?, ?)", id, createdAt)
}

func seedGbook(t *testing.T, db *gorm.DB, id, rid int64, createdAt string) {
	t.Helper()
	mustExec(t, db, "INSERT INTO gbook (id, rid, created_at) VALUES (?, ?, ?)", id, rid, createdAt)
}

func seedPlayFail(t *testing.T, db *gorm.DB, id int64, lastFailAt string) {
	t.Helper()
	mustExec(t, db, "INSERT INTO vod_play_fail (id, last_fail_at) VALUES (?, ?)", id, lastFailAt)
}

// cursorRow is the read shape for assertions against the cursor table.
type cursorRow struct {
	AdminID    int64   `gorm:"column:admin_id"`
	Kind       string  `gorm:"column:kind"`
	LastID     int64   `gorm:"column:last_id"`
	LastReadAt *string `gorm:"column:last_read_at"`
	UpdatedAt  *string `gorm:"column:updated_at"`
}

func readCursor(t *testing.T, db *gorm.DB, adminID int64, kind string) cursorRow {
	t.Helper()
	var row cursorRow
	if err := db.Table("admin_unread_cursor").
		Where("admin_id = ? AND kind = ?", adminID, kind).Take(&row).Error; err != nil {
		t.Fatalf("read cursor (admin=%d kind=%q): %v", adminID, kind, err)
	}
	return row
}

func countCursors(t *testing.T, db *gorm.DB, adminID int64) int64 {
	t.Helper()
	var n int64
	if err := db.Table("admin_unread_cursor").
		Where("admin_id = ?", adminID).Count(&n).Error; err != nil {
		t.Fatalf("count cursors: %v", err)
	}
	return n
}

// ——— 服务集成（kind 未读计数正确） ———

// grantAll is a deterministic adminunread.Authorizer that grants every category
// permission point to a fixed admin id (so Counts/MarkRead see all four kinds).
type grantAll struct{}

func (grantAll) Assert(_ context.Context, _ int64, _ adminunread.Permission) error { return nil }

// TestD12 is the D12 domain acceptance entry for the GormStore adapter. It runs
// the real adminunread.Service over the real GormStore against a real SQL
// database (SQLite) to prove the adapter satisfies the Store contract the
// service depends on, then pins the two concurrency/monotonic guarantees the
// v11 upsert semantics require.
func TestD12(t *testing.T) {
	t.Run("unread_counts_correct_by_kind", testUnreadCountsByKind)
	t.Run("gbook_report_split_and_seed", testGbookReportSplitAndSeed)
	t.Run("playfail_time_watermark", testPlayFailTimeWatermark)
	t.Run("mark_read_advances_cursor", testMarkReadAdvancesCursor)
	t.Run("first_touch_concurrent_no_overwrite", testFirstTouchConcurrentNoOverwrite)
	t.Run("greatest_monotonic_no_rollback", testGreatestMonotonicNoRollback)
}

// testUnreadCountsByKind wires the GormStore into the real adminunread.Service
// and asserts the per-kind unread counts are correct: the first-touch seed only
// surfaces rows from the last 7 days, and each category counts id > last_id for
// its own source.
func testUnreadCountsByKind(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)
	svc := adminunread.New(store, grantAll{})

	now := time.Now().UTC()
	old := now.Add(-8 * 24 * time.Hour).Format(adminunread.TimeLayout) // outside the 7-day window
	recent := now.Add(-time.Hour).Format(adminunread.TimeLayout)       // inside the 7-day window

	seedComment(t, db, 1, old)    // seeded into the cursor (excluded from count)
	seedComment(t, db, 2, recent) // counted
	seedComment(t, db, 3, recent) // counted

	res, err := svc.Counts(ctx, 1)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Counts[adminunread.KindComment] != 2 {
		t.Fatalf("Counts[comment] = %d, want 2 (ids 2,3 > seeded last_id=1)", res.Counts[adminunread.KindComment])
	}
	if res.Total != 2 {
		t.Fatalf("Total = %d, want 2", res.Total)
	}

	// The first touch must have seeded a cursor at id=1 (the max id older than
	// 7 days), not id=0.
	row := readCursor(t, db, 1, adminunread.KindComment)
	if row.LastID != 1 {
		t.Fatalf("seeded comment cursor last_id = %d, want 1", row.LastID)
	}
}

// testGbookReportSplitAndSeed asserts the gbook/report rid split on the real
// GormStore: interleaved rid=0 (gbook) and rid>0 (report) rows seed and count
// independently, so a report row's id never inflates the gbook cursor (or vice
// versa).
func testGbookReportSplitAndSeed(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	old := "2026-01-01 00:00:00"
	recent := "2026-01-09 00:00:00"
	since := "2026-01-03 00:00:00"

	seedGbook(t, db, 1, 0, old)    // gbook old (seed id=1)
	seedGbook(t, db, 10, 42, old)  // report old (seed id=10)
	seedGbook(t, db, 5, 0, recent) // gbook recent
	seedGbook(t, db, 11, 0, recent)

	// gbook: max rid=0 id where created_at < since = 1; count id>1 = {5,11} = 2.
	got, err := store.InitialPrimaryID(ctx, adminunread.KindGbook, since)
	if err != nil || got != 1 {
		t.Fatalf("InitialPrimaryID(gbook) = %d, err=%v; want 1 (report id 10 must not leak)", got, err)
	}
	n, err := store.CountSincePrimaryID(ctx, adminunread.KindGbook, 1)
	if err != nil || n != 2 {
		t.Fatalf("CountSincePrimaryID(gbook,1) = %d, err=%v; want 2", n, err)
	}

	// report: max rid>0 id where created_at < since = 10; count id>10 = 0.
	got, err = store.InitialPrimaryID(ctx, adminunread.KindReport, since)
	if err != nil || got != 10 {
		t.Fatalf("InitialPrimaryID(report) = %d, err=%v; want 10", got, err)
	}
	n, err = store.CountSincePrimaryID(ctx, adminunread.KindReport, 10)
	if err != nil || n != 0 {
		t.Fatalf("CountSincePrimaryID(report,10) = %d, err=%v; want 0", n, err)
	}

	// MaxPrimaryID is scoped per source too.
	maxGbook, err := store.MaxPrimaryID(ctx, adminunread.KindGbook)
	if err != nil || maxGbook != 11 {
		t.Fatalf("MaxPrimaryID(gbook) = %d, err=%v; want 11 (rid=0 max)", maxGbook, err)
	}
	maxReport, err := store.MaxPrimaryID(ctx, adminunread.KindReport)
	if err != nil || maxReport != 10 {
		t.Fatalf("MaxPrimaryID(report) = %d, err=%v; want 10", maxReport, err)
	}
}

// testPlayFailTimeWatermark asserts the playfail source is judged by
// last_fail_at > last_read_at (time, not id), including the NULL row exclusion
// of SQL three-valued logic.
func testPlayFailTimeWatermark(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	seedPlayFail(t, db, 1, "2026-01-09 00:00:00")
	seedPlayFail(t, db, 2, "2026-01-02 00:00:00")
	mustExec(t, db, "INSERT INTO vod_play_fail (id, last_fail_at) VALUES (3, NULL)")

	watermark := "2026-01-03 00:00:00"
	n, err := store.CountSincePlayFailAt(ctx, watermark)
	if err != nil || n != 1 {
		t.Fatalf("CountSincePlayFailAt(%q) = %d, err=%v; want 1 (only id=1; NULL excluded)", watermark, n, err)
	}
}

// testMarkReadAdvancesCursor asserts the service's MarkRead over the GormStore
// advances the cursor to the current max id (monotonic) and zeroes the count.
func testMarkReadAdvancesCursor(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)
	svc := adminunread.New(store, grantAll{})

	now := time.Now().UTC()
	recent := now.Add(-time.Hour).Format(adminunread.TimeLayout)
	seedComment(t, db, 1, recent)
	seedComment(t, db, 2, recent)

	if res, err := svc.Counts(ctx, 1); err != nil || res.Counts[adminunread.KindComment] != 2 {
		t.Fatalf("pre-read Counts = %+v, err=%v; want comment=2", res, err)
	}

	res, err := svc.MarkRead(ctx, 1, adminunread.KindComment)
	if err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if res.Counts[adminunread.KindComment] != 0 {
		t.Fatalf("post-read Counts[comment] = %d, want 0", res.Counts[adminunread.KindComment])
	}

	row := readCursor(t, db, 1, adminunread.KindComment)
	if row.LastID != 2 {
		t.Fatalf("cursor after MarkRead last_id = %d, want 2", row.LastID)
	}
	if row.UpdatedAt == nil || *row.UpdatedAt == "" {
		t.Fatalf("cursor after MarkRead updated_at = %v, want stamped", row.UpdatedAt)
	}
}

// testFirstTouchConcurrentNoOverwrite races N goroutines through InsertCursor
// (the v11 INSERT IGNORE first-touch) against a fresh table and asserts exactly
// one row survives with one of the inserted values — a concurrent first-touch
// never errors and never overwrites the winner's row.
func testFirstTouchConcurrentNoOverwrite(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = store.InsertCursor(ctx, adminunread.Cursor{
				AdminID: 1, Kind: adminunread.KindComment, LastID: int64(i + 1),
			})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("InsertCursor[%d] err = %v, want nil (INSERT IGNORE must never error on the race)", i, err)
		}
	}
	if n := countCursors(t, db, 1); n != 1 {
		t.Fatalf("cursor rows = %d, want exactly 1", n)
	}
	row := readCursor(t, db, 1, adminunread.KindComment)
	if row.LastID < 1 || row.LastID > workers {
		t.Fatalf("surviving cursor last_id = %d, want one of [1..%d]", row.LastID, workers)
	}

	// An existing row must not be overwritten by a later insert (the "loses
	// silently" half of INSERT IGNORE).
	before := readCursor(t, db, 1, adminunread.KindComment)
	if err := store.InsertCursor(ctx, adminunread.Cursor{
		AdminID: 1, Kind: adminunread.KindComment, LastID: 9999,
	}); err != nil {
		t.Fatalf("InsertCursor(duplicate): %v", err)
	}
	after := readCursor(t, db, 1, adminunread.KindComment)
	if after.LastID != before.LastID {
		t.Fatalf("duplicate insert overwrote last_id: %d -> %d", before.LastID, after.LastID)
	}
	if n := countCursors(t, db, 1); n != 1 {
		t.Fatalf("cursor rows after duplicate insert = %d, want 1", n)
	}
}

// testGreatestMonotonicNoRollback asserts the v11 GREATEST upsert: an advance
// never rolls the cursor backwards, for both the primary-key (last_id) and the
// playfail (last_read_at) watermark, including a backwards playfail advance and
// the COALESCE path when the row starts NULL.
func testGreatestMonotonicNoRollback(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	// Primary-key: advance to 10, then attempt a backwards advance to 5.
	if err := store.MarkPrimaryRead(ctx, 1, adminunread.KindComment, 10); err != nil {
		t.Fatalf("MarkPrimaryRead(10): %v", err)
	}
	if err := store.MarkPrimaryRead(ctx, 1, adminunread.KindComment, 5); err != nil {
		t.Fatalf("MarkPrimaryRead(5): %v", err)
	}
	row := readCursor(t, db, 1, adminunread.KindComment)
	if row.LastID != 10 {
		t.Fatalf("primary cursor after backwards advance = %d, want 10 (monotonic)", row.LastID)
	}

	// Playfail: advance to now, then a backwards advance to an older time.
	nowStr := "2026-01-10 12:00:00"
	oldStr := "2026-01-01 00:00:00"
	if err := store.MarkPlayFailRead(ctx, 1, adminunread.KindPlayFail, nowStr); err != nil {
		t.Fatalf("MarkPlayFailRead(now): %v", err)
	}
	if err := store.MarkPlayFailRead(ctx, 1, adminunread.KindPlayFail, oldStr); err != nil {
		t.Fatalf("MarkPlayFailRead(old): %v", err)
	}
	row = readCursor(t, db, 1, adminunread.KindPlayFail)
	if row.LastReadAt == nil || *row.LastReadAt != nowStr {
		t.Fatalf("playfail cursor after backwards advance = %v, want %q (monotonic)", row.LastReadAt, nowStr)
	}

	// The COALESCE path: a primary-kind mark-read on a fresh row also upserts
	// (INSERT when absent), which the playfail advance onto a NULL row covers —
	// assert a fresh admin's playfail cursor can be created by MarkPlayFailRead.
	if err := store.MarkPlayFailRead(ctx, 2, adminunread.KindPlayFail, oldStr); err != nil {
		t.Fatalf("MarkPlayFailRead(new admin): %v", err)
	}
	row2 := readCursor(t, db, 2, adminunread.KindPlayFail)
	if row2.LastReadAt == nil || *row2.LastReadAt != oldStr {
		t.Fatalf("fresh playfail cursor last_read_at = %v, want %q", row2.LastReadAt, oldStr)
	}
}

// ——— 读路径与边界 ———

// TestReadCursorsOmitsMissingKinds asserts ReadCursors returns only the kinds
// that have a row, leaving the missing ones absent (the service then seeds
// them), and normalizes a NULL last_read_at to "".
func TestReadCursorsOmitsMissingKinds(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	if err := store.InsertCursor(ctx, adminunread.Cursor{
		AdminID: 1, Kind: adminunread.KindComment, LastID: 7, LastReadAt: "2026-01-03 00:00:00",
	}); err != nil {
		t.Fatalf("InsertCursor: %v", err)
	}

	rows, err := store.ReadCursors(ctx, 1, []string{adminunread.KindComment, adminunread.KindGbook})
	if err != nil {
		t.Fatalf("ReadCursors: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("ReadCursors len = %d, want 1 (only comment present)", len(rows))
	}
	if c, ok := rows[adminunread.KindComment]; !ok || c.LastID != 7 {
		t.Fatalf("ReadCursors[comment] = %+v, want last_id=7", c)
	}
	if _, ok := rows[adminunread.KindGbook]; ok {
		t.Fatal("ReadCursors returned a missing gbook cursor")
	}

	// A NULL last_read_at decodes to "" (the service then applies its 7-day
	// fallback).
	mustExec(t, db, "INSERT INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at) VALUES (1, ?, 3, NULL)", adminunread.KindPlayFail)
	rows, err = store.ReadCursors(ctx, 1, []string{adminunread.KindPlayFail})
	if err != nil {
		t.Fatalf("ReadCursors(playfail): %v", err)
	}
	if c := rows[adminunread.KindPlayFail]; c.LastReadAt != "" {
		t.Fatalf("playfail LastReadAt = %q, want \"\" for NULL", c.LastReadAt)
	}
}

// TestCountSincePrimaryIDUnknownKind asserts an unknown/playfail kind counts
// zero rows rather than erroring (matching the MemoryStore contract; the
// service only ever calls this with a primary-key kind).
func TestCountSincePrimaryIDUnknownKind(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	seedComment(t, db, 1, "2026-01-01 00:00:00")
	for _, kind := range []string{adminunread.KindPlayFail, "unknown", ""} {
		n, err := store.CountSincePrimaryID(ctx, kind, 0)
		if err != nil || n != 0 {
			t.Fatalf("CountSincePrimaryID(%q) = %d, err=%v; want 0/nil", kind, n, err)
		}
		if max, err := store.MaxPrimaryID(ctx, kind); err != nil || max != 0 {
			t.Fatalf("MaxPrimaryID(%q) = %d, err=%v; want 0/nil", kind, max, err)
		}
	}
}

// TestNormalizeTimeTextAcceptBothFormats pins the read-back normalization for
// the parseTime=true MySQL dialector (RFC3339 text) vs the SQLite/parseTime=false
// literal, both normalized to the canonical TimeLayout.
func TestNormalizeTimeTextAcceptBothFormats(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2026-01-03 12:00:00", "2026-01-03 12:00:00"},
		{"2026-01-03T12:00:00Z", "2026-01-03 12:00:00"},
		{"2026-01-03T12:00:00.5Z", "2026-01-03 12:00:00"},
		{"", ""},
		{"not-a-time", "not-a-time"},
	}
	for _, c := range cases {
		if got := normalizeTimeText(c.in); got != c.want {
			t.Errorf("normalizeTimeText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestInsertCursorReturnsErrorOnBrokenTable asserts a storage error surfaces
// (fail visible) rather than being swallowed as a success.
func TestInsertCursorReturnsErrorOnBrokenTable(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := NewGormStore(db)

	mustExec(t, db, "DROP TABLE admin_unread_cursor")
	if err := store.InsertCursor(ctx, adminunread.Cursor{AdminID: 1, Kind: adminunread.KindComment}); err == nil {
		t.Fatal("InsertCursor on a missing table returned nil, want a storage error")
	}
}
