package schedule

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 schedule_lock / schedule_run shapes.
var schemaDDL = []string{
	`CREATE TABLE schedule_lock (
		schedule_key TEXT PRIMARY KEY,
		status TEXT NOT NULL DEFAULT 'idle',
		current_run_id INTEGER,
		enabled INTEGER NOT NULL DEFAULT 1,
		updated_at TEXT
	)`,
	`CREATE TABLE schedule_run (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		schedule_key TEXT NOT NULL,
		trigger_type TEXT NOT NULL,
		status TEXT NOT NULL,
		admin_id INTEGER,
		started_at TEXT NOT NULL,
		finished_at TEXT,
		output TEXT
	)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (the closest SQLite
// analogue to MySQL row-level FOR UPDATE) and busy_timeout makes concurrent
// transactions wait instead of failing, so the concurrent-dedup test genuinely
// overlaps its triggers.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "schedule.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

func seedLockRow(t *testing.T, db *gorm.DB, key, status string, enabled int8) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO schedule_lock (schedule_key, status, enabled) VALUES (?, ?, ?)",
		key, status, enabled,
	).Error; err != nil {
		t.Fatalf("seed schedule_lock %s: %v", key, err)
	}
}

func seedRunRow(t *testing.T, db *gorm.DB, r Run) int64 {
	t.Helper()
	row := runToScheduleRunRow(r)
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed schedule_run: %v", err)
	}
	return row.ID
}

func countRunRows(t *testing.T, db *gorm.DB, key string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&scheduleRunRow{}).Where("schedule_key = ?", key).Count(&n).Error; err != nil {
		t.Fatalf("count schedule_run: %v", err)
	}
	return n
}

func newGormService(t *testing.T) (*ScheduleService, *gorm.DB) {
	t.Helper()
	db := openTestDB(t)
	seedLockRow(t, db, "buffer_flush", "idle", 1)
	seedLockRow(t, db, "update_check", "idle", 1)
	svc := NewService(DefaultRegistry(), NewGormStore(db), func(_ context.Context, _ int64, _ string) error { return nil })
	svc.now = func() time.Time { return time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC) }
	return svc, db
}

// TestToRunParsesBothTimeFormats locks the schedule_run datetime round-trip:
// the production MySQL dialector (parseTime=true) scans DATETIME columns as
// time.Time, which database/sql re-formats to RFC3339Nano when the destination
// is a string column; the SQLite regression schema returns the bare v11
// 'Y-m-d H:i:s' literal. Both must parse to the same instant — a failure here
// yields a zero StartedAt, which the watchdog misreads as "stuck" and lets a
// duplicate trigger proceed instead of returning 422.
func TestToRunParsesBothTimeFormats(t *testing.T) {
	v11 := "2026-12-16 04:23:35"
	rfc := "2026-12-16T04:23:35Z"

	want := time.Date(2026, 12, 16, 4, 23, 35, 0, time.UTC)

	for _, s := range []string{v11, rfc} {
		row := scheduleRunRow{
			ID:          1,
			ScheduleKey: "buffer_flush",
			TriggerType: triggerTypeManual,
			Status:      RunStatusRunning,
			StartedAt:   s,
		}
		got := row.toRun()
		if !got.StartedAt.Equal(want) {
			t.Fatalf("toRun(StartedAt=%q) = %v, want %v", s, got.StartedAt, want)
		}
	}

	// Unparseable value degrades to the zero time (watchdog treats it as stuck),
	// never a panic.
	if got := parseRunTime("not a time"); !got.IsZero() {
		t.Fatalf("parseRunTime(unparseable) = %v, want zero", got)
	}
	if got := parseRunTime(""); !got.IsZero() {
		t.Fatalf("parseRunTime(empty) = %v, want zero", got)
	}
}

// TestGormTriggerRoundTrip verifies the GORM adapter persists the run row and
// updates the lock row over real SQL.
func TestGormTriggerRoundTrip(t *testing.T) {
	svc, db := newGormService(t)

	run, err := svc.Trigger(context.Background(), "buffer_flush", 7)
	if err != nil {
		t.Fatalf("Trigger error = %v", err)
	}
	if run.ID == 0 {
		t.Fatal("run id = 0, want assigned")
	}
	if countRunRows(t, db, "buffer_flush") != 1 {
		t.Fatalf("schedule_run rows = %d, want 1", countRunRows(t, db, "buffer_flush"))
	}

	var lk scheduleLockRow
	if err := db.Where("schedule_key = ?", "buffer_flush").First(&lk).Error; err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if lk.Status != RunStatusRunning || lk.CurrentRunID == nil || *lk.CurrentRunID != run.ID {
		t.Fatalf("lock = %+v, want running -> %d", lk, run.ID)
	}
}

// TestGormConcurrentTriggerDeduplicates is the G01 acceptance over the real
// GORM adapter: two concurrent triggers for the same key produce exactly one
// running run and one schedule_already_running (422), with a single
// schedule_run row persisted.
func TestGormConcurrentTriggerDeduplicates(t *testing.T) {
	svc, db := newGormService(t)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	runs := make([]Run, 2)
	wg.Add(2)
	go func() { defer wg.Done(); runs[0], errs[0] = svc.Trigger(context.Background(), "buffer_flush", 1) }()
	go func() { defer wg.Done(); runs[1], errs[1] = svc.Trigger(context.Background(), "buffer_flush", 2) }()
	wg.Wait()

	successes, alreadyRunning := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			successes++
			if runs[i].Status != RunStatusRunning {
				t.Fatalf("successful trigger returned status %q", runs[i].Status)
			}
		case Code(err) == CodeScheduleAlreadyRunning:
			alreadyRunning++
		default:
			t.Fatalf("unexpected concurrent trigger error: %v", err)
		}
	}
	if successes != 1 || alreadyRunning != 1 {
		t.Fatalf("successes=%d alreadyRunning=%d, want exactly 1/1", successes, alreadyRunning)
	}

	if n := countRunRows(t, db, "buffer_flush"); n != 1 {
		t.Fatalf("schedule_run rows = %d, want exactly 1", n)
	}
}

// TestGormTriggerDisabledToggleable verifies the disabled branch over SQL.
func TestGormTriggerDisabledToggleable(t *testing.T) {
	svc, db := newGormService(t)
	if err := db.Model(&scheduleLockRow{}).Where("schedule_key = ?", "update_check").
		Update("enabled", 0).Error; err != nil {
		t.Fatalf("disable update_check: %v", err)
	}

	_, err := svc.Trigger(context.Background(), "update_check", 1)
	if Code(err) != CodeScheduleDisabled {
		t.Fatalf("Trigger(disabled) code = %q, want %q (err=%v)", Code(err), CodeScheduleDisabled, err)
	}
	if n := countRunRows(t, db, "update_check"); n != 0 {
		t.Fatalf("schedule_run rows = %d, want 0", n)
	}
}

// TestGormWatchdogReset verifies the watchdog reset branch over SQL: a stuck
// running run is reset to failed and a new run proceeds.
func TestGormWatchdogReset(t *testing.T) {
	svc, db := newGormService(t)
	now := svc.now()
	stuckID := seedRunRow(t, db, Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   now.Add(-2 * time.Hour),
	})
	if err := db.Model(&scheduleLockRow{}).Where("schedule_key = ?", "buffer_flush").
		Updates(map[string]any{"status": RunStatusRunning, "current_run_id": stuckID}).Error; err != nil {
		t.Fatalf("set lock running: %v", err)
	}

	run, err := svc.Trigger(context.Background(), "buffer_flush", 3)
	if err != nil {
		t.Fatalf("Trigger(stuck) error = %v, want success", err)
	}

	var stuck scheduleRunRow
	if err := db.Where("id = ?", stuckID).First(&stuck).Error; err != nil {
		t.Fatalf("read stuck run: %v", err)
	}
	if stuck.Status != RunStatusFailed || stuck.FinishedAt == nil {
		t.Fatalf("stuck run = %+v, want failed with finished_at", stuck)
	}

	if n := countRunRows(t, db, "buffer_flush"); n != 2 {
		t.Fatalf("schedule_run rows = %d, want 2", n)
	}
	var lk scheduleLockRow
	if err := db.Where("schedule_key = ?", "buffer_flush").First(&lk).Error; err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if lk.CurrentRunID == nil || *lk.CurrentRunID != run.ID {
		t.Fatalf("lock.current_run_id = %v, want %d", lk.CurrentRunID, run.ID)
	}
}

// TestGormSetEnabledAndListRunsRoundTrip verifies SetEnabled + ListRuns over
// SQL (the GORM store's remaining interface methods).
func TestGormSetEnabledAndListRunsRoundTrip(t *testing.T) {
	svc, db := newGormService(t)

	if err := svc.SetEnabled(context.Background(), "update_check", false); err != nil {
		t.Fatalf("SetEnabled error = %v", err)
	}
	keys, err := NewGormStore(db).DisabledKeys(context.Background())
	if err != nil {
		t.Fatalf("DisabledKeys error = %v", err)
	}
	if len(keys) != 1 || keys[0] != "update_check" {
		t.Fatalf("DisabledKeys = %v, want [update_check]", keys)
	}

	for i := 0; i < 3; i++ {
		if _, err := svc.Trigger(context.Background(), "buffer_flush", int64(i)); err != nil {
			// First trigger succeeds; subsequent ones hit already_running, so
			// reset the lock between triggers to seed three runs.
			t.Fatalf("Trigger %d error = %v", i, err)
		}
		// reset lock back to idle for the next seed
		if err := db.Model(&scheduleLockRow{}).Where("schedule_key = ?", "buffer_flush").
			Updates(map[string]any{"status": "idle", "current_run_id": nil}).Error; err != nil {
			t.Fatalf("reset lock: %v", err)
		}
	}

	page, err := svc.ListRuns(context.Background(), "buffer_flush", 1, 2)
	if err != nil {
		t.Fatalf("ListRuns error = %v", err)
	}
	if page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("ListRuns = total %d items %d, want 3/2", page.Total, len(page.Items))
	}
	if page.Items[0].ID <= page.Items[1].ID {
		t.Fatalf("runs not newest-first: %d then %d", page.Items[0].ID, page.Items[1].ID)
	}
}
