package t56

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func utc(y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC)
}

// newFixture opens a temp-file SQLite database and builds the real hits service
// over the Store adapter. Only the columns the hits slice touches are created
// (id, hits, hits_day, hits_week, hits_month, hits_at), mirroring the real
// `live` table shape (20260910000007_create_actor_topic_website_live_tables.php:
// 256-281); the remaining live columns carry no information for this slice and
// are omitted. All data is synthetic and the file lives in t.TempDir().
func newFixture(t *testing.T) (*gorm.DB, *hits.Service) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "live-hits.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	if err := db.Exec(`
		CREATE TABLE live (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			hits INTEGER NOT NULL DEFAULT 0,
			hits_day INTEGER NOT NULL DEFAULT 0,
			hits_week INTEGER NOT NULL DEFAULT 0,
			hits_month INTEGER NOT NULL DEFAULT 0,
			hits_at DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create table live: %v", err)
	}

	return db, hits.New(NewStore(db))
}

// seedLive inserts one synthetic live row with an explicit id and an optional
// hits_at (nil = NULL, the never-hit state).
func seedLive(t *testing.T, db *gorm.DB, id, h, d, w, m uint32, at *time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO live (id, hits, hits_day, hits_week, hits_month, hits_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		id, h, d, w, m, at,
	).Error; err != nil {
		t.Fatalf("seed live %d: %v", id, err)
	}
}

// TestStoreReadsSnapshotAndFoldsMissing is the cross-package wiring test: the
// real SQLite Store adapter reads the persisted counter snapshot with the
// DATETIME→unix conversion, maps a NULL hits_at to HitsAt=0, and folds a
// missing row into the zero Snapshot (v11 `?? 0`). The GORM adapter's
// ErrRecordNotFound folding and the NULL-column handling are exercised only
// here, not in the white-box MemoryStore unit tests.
func TestStoreReadsSnapshotAndFoldsMissing(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()

	at := utc(2024, time.June, 5, 0, 0, 0)
	seedLive(t, db, 1, 100, 5, 6, 7, &at)
	seedLive(t, db, 2, 10, 1, 2, 3, nil) // never hit: hits_at NULL

	got, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1) err = %v, want nil", err)
	}
	want := hits.Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: at.Unix()}
	if got != want {
		t.Fatalf("Snapshot(1) = %+v, want %+v", got, want)
	}

	got, err = svc.Snapshot(ctx, 2)
	if err != nil {
		t.Fatalf("Snapshot(2) err = %v, want nil", err)
	}
	wantNull := hits.Snapshot{Hits: 10, HitsDay: 1, HitsWeek: 2, HitsMonth: 3, HitsAt: 0}
	if got != wantNull {
		t.Fatalf("Snapshot(2) = %+v, want %+v (NULL hits_at -> HitsAt 0)", got, wantNull)
	}

	// id 999999 is never inserted → gorm.ErrRecordNotFound → zero Snapshot.
	got, err = svc.Snapshot(ctx, 999999)
	if err != nil {
		t.Fatalf("Snapshot(999999) err = %v, want nil", err)
	}
	if got != (hits.Snapshot{}) {
		t.Fatalf("Snapshot(999999) = %+v, want zero Snapshot", got)
	}
}

// TestCounterColumnWidth verifies the uint32 counters round-trip through the
// real INT UNSIGNED column without wrapping: a row persisted at the v11 column
// cap 4294967295 reads back as MaxCount, not -1 (or some truncated value).
func TestCounterColumnWidth(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()

	seedLive(t, db, 1, hits.MaxCount, hits.MaxCount, 0, 0, nil)

	got, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1) err = %v, want nil", err)
	}
	if got.Hits != hits.MaxCount || got.HitsDay != hits.MaxCount {
		t.Fatalf("Snapshot(1) = %+v, want Hits/HitsDay = MaxCount (%d)", got, hits.MaxCount)
	}
}

// TestMergeNonRollingFlush drives the G4 acceptance over the real table: a
// channel last hit 40 days ago with persisted [100,5,6,7] must NOT roll its
// day/week/month when a buffered chunk of 4 is merged — the live domain flushes
// all four counters unconditionally (v11 LiveHitsFlusher rolling=false), so the
// merged snapshot is [104,9,10,11] and hits_at advances to the flush time.
func TestMergeNonRollingFlush(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()
	now := utc(2024, time.June, 5, 12, 0, 0)

	old := now.AddDate(0, 0, -40)
	seedLive(t, db, 1, 100, 5, 6, 7, &old)

	snap, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1) err = %v, want nil", err)
	}
	got := hits.Merge(snap, 4, now)
	want := hits.Snapshot{Hits: 104, HitsDay: 9, HitsWeek: 10, HitsMonth: 11, HitsAt: now.Unix()}
	if got != want {
		t.Fatalf("Merge(snap, 4, now) = %+v, want %+v", got, want)
	}
}

// TestRollEchoOverPersistedSnapshot drives the echo rule through the real
// DATETIME→unix chain: the persisted hits_at must land the calendar comparison
// correctly — a same-day hit increments day/week/month, a 40-day-old hit resets
// all three to 1 — and the pending buffered increment is added to all four
// counters (v11 HitsRoller::roll).
func TestRollEchoOverPersistedSnapshot(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()
	now := utc(2024, time.June, 5, 12, 0, 0)

	// Same day: hits_at = 2024-06-05 00:00:00, pending 3 buffered hits.
	sameDay := utc(2024, time.June, 5, 0, 0, 0)
	seedLive(t, db, 1, 10, 5, 6, 7, &sameDay)
	snap, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1) err = %v, want nil", err)
	}
	got := hits.Roll(snap, 3, now)
	want := hits.Snapshot{Hits: 14, HitsDay: 9, HitsWeek: 10, HitsMonth: 11, HitsAt: sameDay.Unix()}
	if got != want {
		t.Fatalf("Roll(same-day, 3, now) = %+v, want %+v", got, want)
	}

	// 40 days ago: day/week/month all reset to 1, hits +1.
	old := now.AddDate(0, 0, -40)
	seedLive(t, db, 2, 100, 5, 6, 7, &old)
	snap, err = svc.Snapshot(ctx, 2)
	if err != nil {
		t.Fatalf("Snapshot(2) err = %v, want nil", err)
	}
	got = hits.Roll(snap, 0, now)
	want = hits.Snapshot{Hits: 101, HitsDay: 1, HitsWeek: 1, HitsMonth: 1, HitsAt: old.Unix()}
	if got != want {
		t.Fatalf("Roll(40-day-old, 0, now) = %+v, want %+v", got, want)
	}
}

// TestRollWeekStartsSunday locks the Sunday start-of-week boundary the echo
// uses (v11 getdate()['wday'] / YEARWEEK(x,0)): crossing Saturday→Sunday resets
// hits_week, but crossing Sunday→Monday does NOT (both fall in the same
// Sunday-starting week). This is the real-week boundary the white-box unit
// tests did not pin down, now asserted through the persisted DATETIME.
func TestRollWeekStartsSunday(t *testing.T) {
	db, svc := newFixture(t)
	ctx := context.Background()

	// Case A: Saturday 2024-06-01 23:59:59 → Sunday 2024-06-02 00:00:01.
	// Different day AND different Sunday-starting week → day and week reset,
	// month (June) does not.
	sat := utc(2024, time.June, 1, 23, 59, 59)
	seedLive(t, db, 1, 10, 5, 6, 7, &sat)
	snap, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1) err = %v, want nil", err)
	}
	sunNow := utc(2024, time.June, 2, 0, 0, 1)
	got := hits.Roll(snap, 0, sunNow)
	want := hits.Snapshot{Hits: 11, HitsDay: 1, HitsWeek: 1, HitsMonth: 8, HitsAt: sat.Unix()}
	if got != want {
		t.Fatalf("Roll(Sat 23:59:59, Sun 00:00:01) = %+v, want %+v", got, want)
	}

	// Case B: Sunday 2024-06-02 23:59:59 → Monday 2024-06-03 00:00:01.
	// Different day, but the SAME Sunday-starting week (Sun 06-02 .. Sat 06-08)
	// → day resets, week increments. A Monday-start week would reset here.
	sunEnd := utc(2024, time.June, 2, 23, 59, 59)
	seedLive(t, db, 2, 10, 5, 6, 7, &sunEnd)
	snap, err = svc.Snapshot(ctx, 2)
	if err != nil {
		t.Fatalf("Snapshot(2) err = %v, want nil", err)
	}
	monNow := utc(2024, time.June, 3, 0, 0, 1)
	got = hits.Roll(snap, 0, monNow)
	want = hits.Snapshot{Hits: 11, HitsDay: 1, HitsWeek: 7, HitsMonth: 8, HitsAt: sunEnd.Unix()}
	if got != want {
		t.Fatalf("Roll(Sun 23:59:59, Mon 00:00:01) = %+v, want %+v", got, want)
	}
}
