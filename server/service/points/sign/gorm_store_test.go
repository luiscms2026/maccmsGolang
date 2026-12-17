package sign

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// signSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 sign_log / sign_milestone / sign_milestone_log
// shapes (18-points.md §B, migration 20260910000009): composite primary keys
// (user_id, sign_date) and (user_id, milestone_id), and the idx_date /
// idx_status_days / idx_sort / idx_milestone secondary indexes.
//
// sign_date is stored as TEXT because SQLite has no real DATE type; the
// canonical Y-m-d literal and the RFC3339 text the parseTime=true MySQL driver
// would produce compare identically within the [from, to] window for mid-month
// dates (the only fixture values used), so the BETWEEN predicate behaves like
// the production DATE column.
var signSchemaDDL = []string{
	`CREATE TABLE sign_log (
		user_id INTEGER NOT NULL,
		sign_date TEXT NOT NULL,
		points INTEGER NOT NULL DEFAULT 0,
		serial_days INTEGER NOT NULL DEFAULT 0,
		created_at TEXT,
		PRIMARY KEY (user_id, sign_date)
	)`,
	`CREATE INDEX idx_date ON sign_log (sign_date)`,
	`CREATE TABLE sign_milestone (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		icon TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		sort INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE INDEX idx_status_days ON sign_milestone (status, days)`,
	`CREATE INDEX idx_sort ON sign_milestone (sort)`,
	`CREATE TABLE sign_milestone_log (
		user_id INTEGER NOT NULL,
		milestone_id INTEGER NOT NULL,
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		created_at TEXT,
		PRIMARY KEY (user_id, milestone_id)
	)`,
	`CREATE INDEX idx_milestone ON sign_milestone_log (milestone_id)`,
}

// openSignDB opens a temp-file SQLite database with the synthetic sign schema.
func openSignDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "sign.db")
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
	sqlDB.SetMaxOpenConns(1)
	for _, s := range signSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedSignLog(t *testing.T, db *gorm.DB, userID int64, signDate string, serialDays int) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO sign_log (user_id, sign_date, points, serial_days, created_at) VALUES (?, ?, 0, ?, ?)",
		userID, signDate, serialDays, "2026-12-17 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed sign_log: %v", err)
	}
}

func seedMilestone(t *testing.T, db *gorm.DB, id int64, name string, days, points int, sort, status int) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO sign_milestone (id, name, days, points, sort, status) VALUES (?, ?, ?, ?, ?, ?)",
		id, name, days, points, sort, status,
	).Error; err != nil {
		t.Fatalf("seed sign_milestone: %v", err)
	}
}

func seedClaimed(t *testing.T, db *gorm.DB, userID, milestoneID int64) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO sign_milestone_log (user_id, milestone_id, days, points, created_at) VALUES (?, ?, 0, 0, ?)",
		userID, milestoneID, "2026-12-17 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed sign_milestone_log: %v", err)
	}
}

func countSignLog(t *testing.T, db *gorm.DB, userID int64) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sign_log WHERE user_id = ?", userID).Row().Scan(&n); err != nil {
		t.Fatalf("count sign_log: %v", err)
	}
	return n
}

// TestGormStoreCheckinInsertAndDuplicate pins the acceptance case: the first
// Checkin inserts one row, a same-day repeat returns ErrAlreadySigned
// (sign_already_signed) and leaves exactly one row.
func TestGormStoreCheckinInsertAndDuplicate(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	if err := store.Checkin(ctx, 1, "2026-12-17", 1); err != nil {
		t.Fatalf("first Checkin() = %v, want nil", err)
	}
	if n := countSignLog(t, db, 1); n != 1 {
		t.Fatalf("sign_log rows = %d, want 1", n)
	}

	err := store.Checkin(ctx, 1, "2026-12-17", 2)
	if Code(err) != CodeAlreadySigned {
		t.Fatalf("second Checkin() = %v, want sign_already_signed", err)
	}
	if n := countSignLog(t, db, 1); n != 1 {
		t.Fatalf("sign_log rows after duplicate = %d, want 1", n)
	}

	// A different day for the same user is not a conflict.
	if err := store.Checkin(ctx, 1, "2026-12-18", 2); err != nil {
		t.Fatalf("Checkin(next day) = %v, want nil", err)
	}
	if n := countSignLog(t, db, 1); n != 2 {
		t.Fatalf("sign_log rows after next day = %d, want 2", n)
	}
}

// TestGormStoreSerialDays pins the row lookup: found returns the stored
// serial_days, absent returns ok=false without an error.
func TestGormStoreSerialDays(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedSignLog(t, db, 1, "2026-12-17", 4)

	sd, ok, err := store.SerialDays(ctx, 1, "2026-12-17")
	if err != nil {
		t.Fatalf("SerialDays(found) error = %v, want nil", err)
	}
	if !ok || sd != 4 {
		t.Fatalf("SerialDays(found) = (%d, %v), want (4, true)", sd, ok)
	}

	sd, ok, err = store.SerialDays(ctx, 1, "2026-12-16")
	if err != nil {
		t.Fatalf("SerialDays(absent) error = %v, want nil", err)
	}
	if ok || sd != 0 {
		t.Fatalf("SerialDays(absent) = (%d, %v), want (0, false)", sd, ok)
	}
}

// TestGormStoreSignedDates pins the window read: ascending dates inside [from,
// to], excluding other users and out-of-window rows, and an empty (non-nil)
// slice when nothing matches.
func TestGormStoreSignedDates(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedSignLog(t, db, 1, "2026-12-17", 1)
	seedSignLog(t, db, 1, "2026-12-15", 1)
	seedSignLog(t, db, 1, "2026-11-30", 1) // out of window
	seedSignLog(t, db, 2, "2026-12-16", 1) // other user

	dates, err := store.SignedDates(ctx, 1, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("SignedDates() error = %v, want nil", err)
	}
	want := []string{"2026-12-15", "2026-12-17"}
	if len(dates) != len(want) {
		t.Fatalf("SignedDates() = %v, want %v", dates, want)
	}
	for i := range want {
		if dates[i] != want[i] {
			t.Fatalf("SignedDates()[%d] = %q, want %q", i, dates[i], want[i])
		}
	}

	empty, err := store.SignedDates(ctx, 99, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("SignedDates(empty) error = %v, want nil", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("SignedDates(empty) = %v, want empty non-nil slice", empty)
	}
}

// TestGormStoreSignedDatesNormalizesRFC3339 locks the r19-94 P1 regression: a
// sign_date that arrives as RFC3339 (what the production parseTime=true MySQL
// dialector scans a DATE into) must be normalized back to the canonical Y-m-d
// literal, including mixed-offset and UTC shapes, without losing the ascending
// order.
func TestGormStoreSignedDatesNormalizesRFC3339(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	// Simulate the parseTime=true scan: DATE arrives as RFC3339 text with a
	// fixed offset, RFC3339Nano, and UTC, plus one canonical literal already.
	seedSignLog(t, db, 1, "2026-12-15T00:00:00+08:00", 1)
	seedSignLog(t, db, 1, "2026-12-16T00:00:00.000000+08:00", 2)
	seedSignLog(t, db, 1, "2026-12-17T00:00:00Z", 3)
	seedSignLog(t, db, 1, "2026-12-18", 4)

	dates, err := store.SignedDates(ctx, 1, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("SignedDates() error = %v, want nil", err)
	}
	want := []string{"2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18"}
	if len(dates) != len(want) {
		t.Fatalf("SignedDates() = %v, want %v", dates, want)
	}
	for i := range want {
		if dates[i] != want[i] {
			t.Fatalf("SignedDates()[%d] = %q, want %q (RFC3339 not normalized)", i, dates[i], want[i])
		}
	}
}

// TestGormStoreMilestones pins the enabled-milestone read in v11 display order
// (sort asc, days asc) and the status=1 filter.
func TestGormStoreMilestones(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedMilestone(t, db, 1, "连签 7 天", 7, 100, 20, 1)
	seedMilestone(t, db, 2, "连签 3 天", 3, 30, 10, 1)
	seedMilestone(t, db, 3, "连签 15 天", 15, 300, 30, 1)
	seedMilestone(t, db, 4, "禁用档", 30, 999, 5, 0) // disabled → excluded

	ms, err := store.Milestones(ctx)
	if err != nil {
		t.Fatalf("Milestones() error = %v, want nil", err)
	}
	if len(ms) != 3 {
		t.Fatalf("Milestones() = %+v, want 3 enabled milestones", ms)
	}
	// sort order: id 2 (sort 10), id 1 (sort 20), id 3 (sort 30).
	wantIDs := []int64{2, 1, 3}
	for i, id := range wantIDs {
		if ms[i].ID != id {
			t.Fatalf("Milestones()[%d].ID = %d, want %d (sort order)", i, ms[i].ID, id)
		}
	}
	if ms[0].Name != "连签 3 天" || ms[0].Days != 3 || ms[0].Points != 30 {
		t.Fatalf("Milestones()[0] = %+v, want name/3/30", ms[0])
	}
}

// TestGormStoreClaimedMilestoneIDs pins the claimed-id read: ascending ids for
// the user only, and an empty (non-nil) slice when none exist.
func TestGormStoreClaimedMilestoneIDs(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedClaimed(t, db, 1, 30)
	seedClaimed(t, db, 1, 10)
	seedClaimed(t, db, 2, 99) // other user

	ids, err := store.ClaimedMilestoneIDs(ctx, 1)
	if err != nil {
		t.Fatalf("ClaimedMilestoneIDs() error = %v, want nil", err)
	}
	want := []int64{10, 30}
	if len(ids) != len(want) {
		t.Fatalf("ClaimedMilestoneIDs() = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ClaimedMilestoneIDs()[%d] = %d, want %d", i, ids[i], want[i])
		}
	}

	empty, err := store.ClaimedMilestoneIDs(ctx, 99)
	if err != nil {
		t.Fatalf("ClaimedMilestoneIDs(empty) error = %v, want nil", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("ClaimedMilestoneIDs(empty) = %v, want empty non-nil slice", empty)
	}
}

// TestServiceCheckinGormStore drives the real Service over GormStore to pin the
// acceptance case: same-day double checkin yields one row and the 422
// sign_already_signed code.
func TestServiceCheckinGormStore(t *testing.T) {
	db := openSignDB(t)
	svc := NewService(NewGormStore(db))
	svc.now = fixedClock(2026, 12, 17, 0, 0)
	ctx := context.Background()

	first, err := svc.Checkin(ctx, 1)
	if err != nil {
		t.Fatalf("first Checkin() = %v, want nil", err)
	}
	if !first.SignedToday || first.SerialDays != 1 || first.SignDate != "2026-12-17" {
		t.Fatalf("first Checkin() = %+v, want signed today serial 1", first)
	}

	_, err = svc.Checkin(ctx, 1)
	if Code(err) != CodeAlreadySigned {
		t.Fatalf("second Checkin() = %v, want sign_already_signed", err)
	}
	if n := countSignLog(t, db, 1); n != 1 {
		t.Fatalf("sign_log rows = %d, want 1", n)
	}
}

// TestServiceInfoGormStore drives the real Service over GormStore to pin the
// acceptance case: Info returns the streak, the current month's signed dates
// and the milestone claim statuses computed from the streak.
func TestServiceInfoGormStore(t *testing.T) {
	db := openSignDB(t)
	svc := NewService(NewGormStore(db))
	svc.now = fixedClock(2026, 12, 17, 0, 0)
	ctx := context.Background()

	// Streak 2026-12-15..17 (serial 1..3).
	for i, d := range []string{"2026-12-15", "2026-12-16", "2026-12-17"} {
		seedSignLog(t, db, 1, d, i+1)
	}
	seedMilestone(t, db, 1, "连签 3 天", 3, 30, 10, 1)
	seedMilestone(t, db, 2, "连签 7 天", 7, 100, 20, 1)
	seedClaimed(t, db, 1, 1)

	info, err := svc.Info(ctx, 1)
	if err != nil {
		t.Fatalf("Info() error = %v, want nil", err)
	}
	if !info.SignedToday || info.SerialDays != 3 {
		t.Fatalf("Info() = signed_today=%v serial=%d, want true/3", info.SignedToday, info.SerialDays)
	}
	wantDates := []string{"2026-12-15", "2026-12-16", "2026-12-17"}
	if len(info.SignedDates) != len(wantDates) {
		t.Fatalf("Info().SignedDates = %v, want %v", info.SignedDates, wantDates)
	}
	for i := range wantDates {
		if info.SignedDates[i] != wantDates[i] {
			t.Fatalf("Info().SignedDates[%d] = %q, want %q", i, info.SignedDates[i], wantDates[i])
		}
	}
	if len(info.Milestones) != 2 {
		t.Fatalf("Info().Milestones = %+v, want 2", info.Milestones)
	}
	m1, m2 := info.Milestones[0], info.Milestones[1]
	if m1.ID != 1 || !m1.Achieved || !m1.Claimed || m1.Claimable {
		t.Fatalf("milestone 1 = %+v, want achieved+claimed", m1)
	}
	if m2.ID != 2 || m2.Achieved || m2.Claimed || m2.Claimable {
		t.Fatalf("milestone 2 = %+v, want not achieved/claimed/claimable", m2)
	}
}

// TestServiceReadErrorPropagatesGormStore pins the acceptance case: a store
// read/write failure is surfaced unchanged (not silently treated as "no row").
// Closing the database makes the first read (SerialDays) fail for both Info and
// Checkin's serialLookup.
func TestServiceReadErrorPropagatesGormStore(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	svc := NewService(store)
	svc.now = fixedClock(2026, 12, 17, 0, 0)
	ctx := context.Background()

	seedSignLog(t, db, 1, "2026-12-17", 1)

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	if _, err := svc.Info(ctx, 1); err == nil {
		t.Fatal("Info() after close = nil, want error (read failure not swallowed)")
	}
	if _, err := svc.Checkin(ctx, 1); err == nil {
		t.Fatal("Checkin() after close = nil, want error (write failure not swallowed)")
	}
}

// TestGormStoreSignedDatesReadErrorPropagates locks the SignedDates read-error
// branch: a failed sign_log read is surfaced unchanged, not turned into an
// empty window.
func TestGormStoreSignedDatesReadErrorPropagates(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedSignLog(t, db, 1, "2026-12-17", 1)
	if err := db.Exec("DROP TABLE sign_log").Error; err != nil {
		t.Fatalf("drop sign_log: %v", err)
	}
	if _, err := store.SignedDates(ctx, 1, "2026-12-01", "2026-12-31"); err == nil {
		t.Fatal("SignedDates() after drop = nil, want error (read failure not swallowed)")
	}
}

// TestGormStoreMilestonesReadErrorPropagates locks the Milestones read-error
// branch: a failed sign_milestone read is surfaced unchanged.
func TestGormStoreMilestonesReadErrorPropagates(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	if err := db.Exec("DROP TABLE sign_milestone").Error; err != nil {
		t.Fatalf("drop sign_milestone: %v", err)
	}
	if _, err := store.Milestones(ctx); err == nil {
		t.Fatal("Milestones() after drop = nil, want error (read failure not swallowed)")
	}
}

// TestGormStoreClaimedMilestoneIDsReadErrorPropagates locks the
// ClaimedMilestoneIDs read-error branch: a failed sign_milestone_log read is
// surfaced unchanged.
func TestGormStoreClaimedMilestoneIDsReadErrorPropagates(t *testing.T) {
	db := openSignDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedClaimed(t, db, 1, 10)
	if err := db.Exec("DROP TABLE sign_milestone_log").Error; err != nil {
		t.Fatalf("drop sign_milestone_log: %v", err)
	}
	if _, err := store.ClaimedMilestoneIDs(ctx, 1); err == nil {
		t.Fatal("ClaimedMilestoneIDs() after drop = nil, want error (read failure not swallowed)")
	}
}
