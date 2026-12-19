package datareplaceprune

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/datareplace"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedNow is the wall clock the tests pin the cutoff to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// openDB opens a temp-file SQLite database with only the datareplace task
// tables, mirroring the v11 migration. The tables have no soft-delete column on
// purpose: a prune that tried a soft delete would fail, locking the hard-DELETE
// contract.
func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "datareplace_prune.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&datareplace.DataReplaceTask{}, &datareplace.DataReplaceTaskRow{}); err != nil {
		t.Fatalf("migrate datareplace tables: %v", err)
	}
	return db
}

func newTestCommand(db *gorm.DB) *Command {
	c := New(db)
	c.now = func() time.Time { return fixedNow }
	return c
}

// insertTask inserts a task with an explicit status and created_at. Only the
// columns the prune touches matter; the rest are synthetic placeholders.
func insertTask(t *testing.T, db *gorm.DB, id uint64, status datareplace.Status, createdAt time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO data_replace_task (id, status, table_name, field_name, search_value, replace_value, fingerprint, matched_count, created_at)
		 VALUES (?, ?, 'vod', 'name', 'a', 'b', 'fp', 0, ?)`,
		id, int8(status), createdAt,
	).Error; err != nil {
		t.Fatalf("insert task %d: %v", id, err)
	}
}

// insertTaskNullCreated inserts a task whose created_at is NULL.
func insertTaskNullCreated(t *testing.T, db *gorm.DB, id uint64, status datareplace.Status) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO data_replace_task (id, status, table_name, field_name, search_value, replace_value, fingerprint, matched_count, created_at)
		 VALUES (?, ?, 'vod', 'name', 'a', 'b', 'fp', 0, NULL)`,
		id, int8(status),
	).Error; err != nil {
		t.Fatalf("insert task %d (null created_at): %v", id, err)
	}
}

// insertRow inserts one snapshot row for a task.
func insertRow(t *testing.T, db *gorm.DB, id uint64, taskID uint64) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO data_replace_task_row (id, task_id, row_id, status, old_value) VALUES (?, ?, ?, 0, 'old')`,
		id, taskID, taskID,
	).Error; err != nil {
		t.Fatalf("insert row %d for task %d: %v", id, taskID, err)
	}
}

func countTasks(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table("data_replace_task").Count(&n).Error; err != nil {
		t.Fatalf("count data_replace_task: %v", err)
	}
	return n
}

func countRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table("data_replace_task_row").Count(&n).Error; err != nil {
		t.Fatalf("count data_replace_task_row: %v", err)
	}
	return n
}

func readTaskIDs(t *testing.T, db *gorm.DB) []uint64 {
	t.Helper()
	var ids []uint64
	if err := db.Table("data_replace_task").Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatalf("pluck data_replace_task ids: %v", err)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func readRowTaskIDs(t *testing.T, db *gorm.DB) []uint64 {
	t.Helper()
	var ids []uint64
	if err := db.Table("data_replace_task_row").Order("task_id").Pluck("task_id", &ids).Error; err != nil {
		t.Fatalf("pluck data_replace_task_row task_ids: %v", err)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func equalIDs(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestRunDeletesOnlyExpiredFinishedTasks locks the core contract: only
// done/failed tasks whose created_at is strictly older than now-days*86400s are
// removed (together with their snapshots); recent tasks, and queued/running
// tasks of any age, survive. The boundary (created_at exactly at the cutoff)
// survives the strict less-than comparison.
func TestRunDeletesOnlyExpiredFinishedTasks(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)

	// Expired finished tasks (older than 365 days) → deleted.
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 1, 1)
	insertTask(t, db, 2, datareplace.StatusFailed, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 2, 2)
	// Recent done task → survives.
	insertTask(t, db, 3, datareplace.StatusDone, fixedNow.Add(-time.Hour))
	insertRow(t, db, 3, 3)
	// Expired queued/running tasks → survive (never touched, any age).
	insertTask(t, db, 4, datareplace.StatusQueued, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 4, 4)
	insertTask(t, db, 5, datareplace.StatusRunning, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 5, 5)
	// Boundary done task: exactly the 365-day cutoff → survives (strict <).
	insertTask(t, db, 6, datareplace.StatusDone, fixedNow.Add(-365*24*time.Hour))
	insertRow(t, db, 6, 6)

	res, err := newTestCommand(db).Run(ctx, "365")
	if err != nil {
		t.Fatalf("Run(\"365\") = %v, want nil", err)
	}
	if res.Skipped || res.Days != 365 || res.Deleted != 2 {
		t.Fatalf("Run(\"365\") = %+v, want Days=365 Deleted=2 Skipped=false", res)
	}

	if got, want := readTaskIDs(t, db), []uint64{3, 4, 5, 6}; !equalIDs(got, want) {
		t.Fatalf("data_replace_task after prune = %v, want %v", got, want)
	}
	// Snapshot rows were removed in the same pass, with no orphan rows left
	// behind (only the surviving tasks' snapshots remain).
	if got, want := readRowTaskIDs(t, db), []uint64{3, 4, 5, 6}; !equalIDs(got, want) {
		t.Fatalf("data_replace_task_row after prune = %v, want %v (no orphans)", got, want)
	}
}

// TestRunDaysZeroSkips locks the --days=0 contract: skip with Skipped=true, no
// database access, no delete (v11 returns 0 immediately).
func TestRunDaysZeroSkips(t *testing.T) {
	db := openDB(t)
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 1, 1)

	res, err := newTestCommand(db).Run(context.Background(), "0")
	if err != nil {
		t.Fatalf("Run(\"0\") = %v, want nil", err)
	}
	if !res.Skipped || res.Days != 0 || res.Deleted != 0 {
		t.Fatalf("Run(\"0\") = %+v, want Skipped=true Days=0 Deleted=0", res)
	}
	if n := countTasks(t, db); n != 1 {
		t.Fatalf("Run(\"0\") must not delete: tasks=%d, want 1", n)
	}
	if n := countRows(t, db); n != 1 {
		t.Fatalf("Run(\"0\") must not delete snapshots: rows=%d, want 1", n)
	}
}

// TestRunOmittedDaysUsesDefault locks the schedule path: an empty --days
// resolves the window to the hard-coded 365-day default (v11 DEFAULT_DAYS,
// not wired into ConfigService).
func TestRunOmittedDaysUsesDefault(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 1, 1)
	insertTask(t, db, 2, datareplace.StatusDone, fixedNow.Add(-time.Hour))
	insertRow(t, db, 2, 2)

	res, err := newTestCommand(db).Run(ctx, "")
	if err != nil {
		t.Fatalf("Run(\"\") = %v, want nil", err)
	}
	if res.Skipped || res.Days != 365 || res.Deleted != 1 {
		t.Fatalf("Run(\"\") = %+v, want Days=365 Deleted=1 Skipped=false", res)
	}
	if got, want := readTaskIDs(t, db), []uint64{2}; !equalIDs(got, want) {
		t.Fatalf("data_replace_task after Run(\"\") = %v, want %v", got, want)
	}
}

// TestRunDaysInvalidFailsClosed locks the validation bounds: negative,
// over-large and non-integer --days values return ErrInvalidDays (→ non-zero
// exit code) and must not mutate either table. The acceptance-style 99999 is
// covered.
func TestRunDaysInvalidFailsClosed(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		opt  string
	}{
		{"negative", "-1"},
		{"above_max", "3651"},
		{"acceptance_99999", "99999"},
		{"non_integer", "abc"},
		{"fraction", "1.5"},
		{"whitespace", " 30"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := openDB(t)
			insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
			insertRow(t, db, 1, 1)

			res, err := newTestCommand(db).Run(ctx, c.opt)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Run(%q) err = %v, want ErrInvalidDays", c.opt, err)
			}
			if res != (Result{}) {
				t.Fatalf("Run(%q) res = %+v, want zero Result", c.opt, res)
			}
			if n := countTasks(t, db); n != 1 {
				t.Fatalf("Run(%q) must not delete: tasks=%d, want 1", c.opt, n)
			}
			if n := countRows(t, db); n != 1 {
				t.Fatalf("Run(%q) must not delete snapshots: rows=%d, want 1", c.opt, n)
			}
		})
	}
}

// TestRunMissingDependencyFailsClosed locks the wiring precondition: a nil db
// fails closed with ErrMissingDependency, never panics and never fabricates
// success.
func TestRunMissingDependencyFailsClosed(t *testing.T) {
	if _, err := New(nil).Run(context.Background(), "365"); !errors.Is(err, ErrMissingDependency) {
		t.Fatalf("Run(nil db) err = %v, want ErrMissingDependency", err)
	}
}

// TestRunStoreErrorPropagatesAndRollsBack pins the transaction + failure-path
// contract: when the snapshot delete fails after the expired set is selected,
// the error surfaces verbatim and the parent task delete is rolled back (the
// two DELETEs are one transaction, v11 12E round-2 P2), so no half-pruned state
// is committed.
func TestRunStoreErrorPropagatesAndRollsBack(t *testing.T) {
	db := openDB(t)
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 1, 1)
	if err := db.Exec("DROP TABLE data_replace_task_row").Error; err != nil {
		t.Fatalf("drop row table: %v", err)
	}

	_, err := newTestCommand(db).Run(context.Background(), "365")
	if err == nil {
		t.Fatal("Run store error = nil, want the raw DB error")
	}
	if errors.Is(err, ErrInvalidDays) || errors.Is(err, ErrMissingDependency) {
		t.Fatalf("Run store error = %v, must not be rewritten into a business error", err)
	}
	// The parent task delete is rolled back: the task still exists.
	if n := countTasks(t, db); n != 1 {
		t.Fatalf("Run store error must roll back the task delete: tasks=%d, want 1", n)
	}
}

// TestRunStoreErrorPropagates locks the query-failure path: a store error on the
// expired-set SELECT surfaces verbatim (never rewritten into a zero result or a
// fake success).
func TestRunStoreErrorPropagates(t *testing.T) {
	db := openDB(t)
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	if err := db.Exec("DROP TABLE data_replace_task").Error; err != nil {
		t.Fatalf("drop task table: %v", err)
	}

	_, err := newTestCommand(db).Run(context.Background(), "365")
	if err == nil {
		t.Fatal("Run store error = nil, want the raw DB error")
	}
	if errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Run store error = %v, must not be rewritten into ErrInvalidDays", err)
	}
}

// TestRunIdempotentRepeat locks the scheduler re-run contract: a second pass
// over an already-pruned table deletes zero further rows and reports Deleted=0
// (at-least-once re-delivery of the daily task is harmless).
func TestRunIdempotentRepeat(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 1, 1)
	insertTask(t, db, 2, datareplace.StatusDone, fixedNow.Add(-time.Hour))
	insertRow(t, db, 2, 2)

	c := newTestCommand(db)

	first, err := c.Run(ctx, "365")
	if err != nil {
		t.Fatalf("Run(\"365\") first = %v", err)
	}
	if first.Deleted != 1 {
		t.Fatalf("Run(\"365\") first Deleted = %d, want 1", first.Deleted)
	}

	second, err := c.Run(ctx, "365")
	if err != nil {
		t.Fatalf("Run(\"365\") second = %v", err)
	}
	if second.Deleted != 0 {
		t.Fatalf("Run(\"365\") second Deleted = %d, want 0 (idempotent re-run)", second.Deleted)
	}
	if got, want := readTaskIDs(t, db), []uint64{2}; !equalIDs(got, want) {
		t.Fatalf("data_replace_task after two passes = %v, want only %v", got, want)
	}
}

// TestRunRetainsNullCreatedAt pins the NULL created_at contract: a finished task
// whose created_at is NULL is never matched by `created_at < threshold` (NULL
// comparison is NULL, not true), so it survives.
func TestRunRetainsNullCreatedAt(t *testing.T) {
	db := openDB(t)
	insertTaskNullCreated(t, db, 1, datareplace.StatusDone)
	insertRow(t, db, 1, 1)
	insertTask(t, db, 2, datareplace.StatusDone, fixedNow.Add(-400*24*time.Hour))
	insertRow(t, db, 2, 2)

	res, err := newTestCommand(db).Run(context.Background(), "365")
	if err != nil {
		t.Fatalf("Run(\"365\") = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Run(\"365\") Deleted = %d, want 1 (only the dated row)", res.Deleted)
	}
	if got, want := readTaskIDs(t, db), []uint64{1}; !equalIDs(got, want) {
		t.Fatalf("data_replace_task after prune = %v, want %v", got, want)
	}
}

// TestRunNoExpiredTasksOutput locks the empty-result branch: when nothing is
// expired the pass succeeds with Deleted=0 and the v11 "no expired" output.
func TestRunNoExpiredTasksOutput(t *testing.T) {
	db := openDB(t)
	insertTask(t, db, 1, datareplace.StatusDone, fixedNow.Add(-time.Hour))

	res, err := newTestCommand(db).Run(context.Background(), "365")
	if err != nil {
		t.Fatalf("Run(\"365\") = %v, want nil", err)
	}
	if res.Skipped || res.Deleted != 0 {
		t.Fatalf("Run(\"365\") = %+v, want Deleted=0 Skipped=false", res)
	}
	if got := res.Output(); got != "没有超过保留期的已完结任务" {
		t.Fatalf("Output() = %q, want the v11 no-expired line", got)
	}
}

// TestOutputMessagesAreExact pins the v11 command output strings so a drift in
// the recorded run.output text is caught.
func TestOutputMessagesAreExact(t *testing.T) {
	if got := (Result{Skipped: true}).Output(); got != "保留天数为 0，跳过清理" {
		t.Fatalf("skip output = %q", got)
	}
	if got := (Result{}).Output(); got != "没有超过保留期的已完结任务" {
		t.Fatalf("empty output = %q", got)
	}
	if got := (Result{Days: 365, Deleted: 7}).Output(); got != "已清理 7 条超过 365 天的已完结批量替换任务（含原值快照）" {
		t.Fatalf("done output = %q", got)
	}
	if !strings.Contains((Result{Days: 9, Deleted: 4}).Output(), "已清理 4 条超过 9 天") {
		t.Fatalf("done output lacks the count/days: %q", (Result{Days: 9, Deleted: 4}).Output())
	}
}
