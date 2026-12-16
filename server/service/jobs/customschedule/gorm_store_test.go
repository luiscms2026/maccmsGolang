package customschedule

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
// mirroring the v11 custom_schedule_task shape (name UNIQUE, param JSON text,
// claim_seq default 0).
var schemaDDL = []string{
	`CREATE TABLE custom_schedule_task (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		description TEXT NOT NULL DEFAULT '',
		action_type TEXT NOT NULL,
		param TEXT NOT NULL,
		schedule_type TEXT NOT NULL,
		interval_sec INTEGER,
		weeks TEXT,
		hours TEXT,
		status INTEGER NOT NULL DEFAULT 1,
		last_run_at TEXT,
		last_status TEXT,
		last_error TEXT,
		next_run_at TEXT NOT NULL,
		claim_seq INTEGER NOT NULL DEFAULT 0,
		created_by INTEGER NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (the closest SQLite
// analogue to MySQL row-level locking) and busy_timeout makes concurrent
// transactions wait instead of failing, so the concurrent-claim test genuinely
// overlaps its two condition updates.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "customschedule.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

var (
	tNow   = time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)
	tNext  = time.Date(2026, 9, 24, 11, 0, 0, 0, time.UTC)
	tNext2 = time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
)

// seedGormTask inserts a task via the store and returns it.
func seedGormTask(t *testing.T, store *GormStore, name string) Task {
	t.Helper()
	task, err := store.Create(context.Background(), Task{
		Name:         name,
		Description:  "",
		ActionType:   "collect_run",
		Param:        map[string]any{},
		ScheduleType: ScheduleTypeInterval,
		IntervalSec:  int64Ptr(3600),
		Status:       StatusEnabled,
		NextRunAt:    tNow,
		ClaimSeq:     0,
		CreatedBy:    1,
		CreatedAt:    tNow,
		UpdatedAt:    tNow,
	})
	if err != nil {
		t.Fatalf("seed task %q: %v", name, err)
	}
	return task
}

func TestGormCreateDuplicateName(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	seedGormTask(t, store, "dup")
	_, err := store.Create(context.Background(), Task{
		Name: "dup", Description: "", ActionType: "cache_purge", Param: map[string]any{},
		ScheduleType: ScheduleTypeInterval, IntervalSec: int64Ptr(60), Status: StatusEnabled,
		NextRunAt: tNow, CreatedBy: 1, CreatedAt: tNow, UpdatedAt: tNow,
	})
	if Code(err) != CodeNameDuplicate {
		t.Fatalf("Create(duplicate) code = %q, want %q (err=%v)", Code(err), CodeNameDuplicate, err)
	}
}

func TestGormUpdateDuplicateName(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	seedGormTask(t, store, "a")
	b := seedGormTask(t, store, "b")

	_, err := store.Update(context.Background(), b.ID, TaskAttrs{
		Name: "a", Description: "", ActionType: "collect_run", Param: map[string]any{},
		ScheduleType: ScheduleTypeInterval, IntervalSec: int64Ptr(3600), Status: StatusEnabled, NextRunAt: tNow,
	}, tNow)
	if Code(err) != CodeNameDuplicate {
		t.Fatalf("Update(duplicate) code = %q, want %q (err=%v)", Code(err), CodeNameDuplicate, err)
	}
}

func TestGormUpdateMissing(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	_, err := store.Update(context.Background(), 999, TaskAttrs{
		Name: "x", Description: "", ActionType: "collect_run", Param: map[string]any{},
		ScheduleType: ScheduleTypeInterval, IntervalSec: int64Ptr(3600), Status: StatusEnabled, NextRunAt: tNow,
	}, tNow)
	if Code(err) != CodeNotFound {
		t.Fatalf("Update(missing) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

func TestGormClaimRunAdvances(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	task := seedGormTask(t, store, "claim")

	claimed, err := store.ClaimRun(context.Background(), task.ID, tNow, 0, tNow, tNext)
	if err != nil {
		t.Fatalf("ClaimRun error = %v", err)
	}
	if claimed.ClaimSeq != 1 {
		t.Fatalf("claim_seq = %d, want 1", claimed.ClaimSeq)
	}
	if !claimed.NextRunAt.Equal(tNext) {
		t.Fatalf("next_run_at = %v, want %v", claimed.NextRunAt, tNext)
	}
	if claimed.LastRunAt == nil || !claimed.LastRunAt.Equal(tNow) {
		t.Fatalf("last_run_at = %v, want %v", claimed.LastRunAt, tNow)
	}
}

func TestGormClaimRunBusyOnStaleSnapshot(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	task := seedGormTask(t, store, "busy")

	// First claim with the fresh snapshot wins.
	if _, err := store.ClaimRun(context.Background(), task.ID, tNow, 0, tNow, tNext); err != nil {
		t.Fatalf("first ClaimRun error = %v", err)
	}
	// A second claim reusing the now-stale (next_run_at=tNow, claim_seq=0)
	// snapshot must lose → busy.
	if _, err := store.ClaimRun(context.Background(), task.ID, tNow, 0, tNow, tNext2); Code(err) != CodeBusy {
		t.Fatalf("second ClaimRun code = %q, want %q (err=%v)", Code(err), CodeBusy, err)
	}
}

func TestGormConcurrentClaimExactlyOneWins(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	task := seedGormTask(t, store, "race")

	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = store.ClaimRun(context.Background(), task.ID, tNow, 0, tNow, tNext)
		}(i)
	}
	wg.Wait()

	var wins, busy int
	for _, err := range results {
		switch Code(err) {
		case "":
			wins++
		case CodeBusy:
			busy++
		default:
			t.Fatalf("unexpected claim error: %v", err)
		}
	}
	if wins != 1 || busy != 1 {
		t.Fatalf("concurrent claim wins=%d busy=%d, want exactly 1/1", wins, busy)
	}
}

func TestGormBatchStatusCountsExisting(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	a := seedGormTask(t, store, "a")
	seedGormTask(t, store, "b")

	n, err := store.BatchStatus(context.Background(), []int64{a.ID, a.ID, 9999}, StatusDisabled)
	if err != nil {
		t.Fatalf("BatchStatus error = %v", err)
	}
	if n != 1 {
		t.Fatalf("BatchStatus count = %d, want 1 (only a exists in [a,a,9999])", n)
	}
	got, err := store.Get(context.Background(), a.ID)
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}
	if got.Status != StatusDisabled {
		t.Fatalf("status = %d, want disabled", got.Status)
	}
}

func TestGormRunEndToEnd(t *testing.T) {
	store := NewGormStore(openTestDB(t))
	var enqueued []int64
	svc := NewService(DefaultActionRegistry(), store, func(_ context.Context, id int64) error {
		enqueued = append(enqueued, id)
		return nil
	})
	svc.now = fixedNow

	created, err := svc.Create(context.Background(), validIntervalInput(), 7)
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	res, err := svc.Run(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if !res.Queued || len(enqueued) != 1 || enqueued[0] != created.ID {
		t.Fatalf("Run result = %+v, enqueued = %v", res, enqueued)
	}
	if !res.NextRunAt.Equal(fixedNow().Add(3600 * time.Second)) {
		t.Fatalf("Run next_run_at = %v, want %v", res.NextRunAt, fixedNow().Add(3600*time.Second))
	}
}
