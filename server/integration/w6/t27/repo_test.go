package t27

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database, creates the collect_run table
// (only the columns the progress slice touches, mirroring
// database/migrations/20260914000002_create_collect_run_table.php), and wires
// the real progress.Service over the GORM adapter. All data is synthetic and
// the file lives in t.TempDir(). The service is driven as-is: no business rule
// is re-implemented here, only the persistence wiring is exercised.
func newFixture(t *testing.T) (*gorm.DB, *progress.Service, progress.Repository) {
	t.Helper()
	return openFixture(t, 4)
}

// newFixtureSingleConn is newFixture with a one-connection pool so concurrent
// callers serialize at the driver level (the closest SQLite analogue to the
// row-level serialization MySQL's conditional UPDATE provides).
func newFixtureSingleConn(t *testing.T) (*gorm.DB, *progress.Service, progress.Repository) {
	t.Helper()
	return openFixture(t, 1)
}

func openFixture(t *testing.T, maxConns int) (*gorm.DB, *progress.Service, progress.Repository) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t27.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	sqlDB.SetMaxOpenConns(maxConns)

	if err := db.Exec(`CREATE TABLE collect_run (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		collect_id INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		param TEXT,
		current_page INTEGER NOT NULL DEFAULT 0,
		total_pages INTEGER NOT NULL DEFAULT 0,
		success_count INTEGER NOT NULL DEFAULT 0,
		skipped_count INTEGER NOT NULL DEFAULT 0,
		failed_count INTEGER NOT NULL DEFAULT 0,
		last_error TEXT,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create collect_run: %v", err)
	}

	repo := NewRepo(db)
	return db, progress.New(repo), repo
}

// seedRun inserts one synthetic collect_run row with an explicit id. lastErr
// of "" becomes SQL NULL (the v11 default for an untouched last_error).
func seedRun(t *testing.T, db *gorm.DB, id int64, collectID int64, st progress.Status, currentPage, totalPages, success, skipped, failed int, lastErr string) {
	t.Helper()
	now := time.Now()
	var le interface{}
	if lastErr == "" {
		le = nil
	} else {
		le = lastErr
	}
	if err := db.Exec(
		`INSERT INTO collect_run
		 (id, collect_id, status, current_page, total_pages, success_count, skipped_count, failed_count, last_error, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, collectID, st, currentPage, totalPages, success, skipped, failed, le, now, now,
	).Error; err != nil {
		t.Fatalf("seed run %d: %v", id, err)
	}
}

// runRow is the scan shape for reading a collect_run row back from SQLite.
type runRow struct {
	ID           int64
	CollectID    int64
	Status       int8
	CurrentPage  int
	TotalPages   int
	SuccessCount int
	SkippedCount int
	FailedCount  int
	LastError    sql.NullString
}

func readRun(t *testing.T, db *gorm.DB, id int64) runRow {
	t.Helper()
	var row runRow
	if err := db.Table("collect_run").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read run %d: %v", id, err)
	}
	return row
}

// TestD10 is the D10 domain entry. G02 is the breakpoint re-delivery
// acceptance (断点续采不重复计数); terminal_protection is the C-section
// failure-branch guard the same slice owns.
func TestD10(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("breakpoint_advances_once", testD10G02BreakpointAdvancesOnce)
		t.Run("concurrent_duplicate_delivery_single_apply", testD10G02ConcurrentDuplicateDelivery)
		t.Run("out_of_order_page_skipped", testD10G02OutOfOrderPageSkipped)
		t.Run("done_not_rewound_by_late_page", testD10G02DoneNotRewoundByLatePage)
	})
	t.Run("terminal_protection", func(t *testing.T) {
		t.Run("mark_failed_running_to_failed", testD10TerminalMarkFailedRunning)
		t.Run("mark_failed_terminal_not_rewound", testD10TerminalMarkFailedNotRewound)
		t.Run("record_transient_error_keeps_running", testD10TerminalRecordTransientError)
		t.Run("record_transient_error_terminal_ignored", testD10TerminalRecordTransientErrorIgnored)
	})
	t.Run("status_and_total_pages_wiring", func(t *testing.T) {
		t.Run("set_total_pages_then_final_page_done", testD10SetTotalPagesThenFinalPageDone)
		t.Run("status_not_found_maps_err", testD10StatusNotFoundMapsErr)
		t.Run("is_cancelled_reflects_status", testD10IsCancelledReflectsStatus)
	})
}

// testD10G02BreakpointAdvancesOnce verifies G02 over the real SQL adapter: the
// first CompletePage(page=3) from current_page=2 applies exactly once, the
// replay of the same page matches no row (RowsAffected=0) and must not
// double-count.
func testD10G02BreakpointAdvancesOnce(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 2, 0, 0, 0, 0, "")

	applied, err := svc.CompletePage(ctx, 1, 3, 4, 5, 6, 7)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if !applied {
		t.Fatal("first CompletePage(page=3) applied = false, want true")
	}
	got := readRun(t, db, 1)
	if got.CurrentPage != 3 || got.SuccessCount != 9 || got.SkippedCount != 6 || got.FailedCount != 7 {
		t.Fatalf("run after first page = %+v, want current_page=3 counts=(9,6,7)", got)
	}
	if got.Status != int8(progress.Running) {
		t.Fatalf("status = %d, want running (total_pages still 0)", got.Status)
	}

	// Replay the same page: the SQL guard current_page=page-1 no longer
	// matches, so nothing changes.
	applied, err = svc.CompletePage(ctx, 1, 3, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("replay CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("replayed CompletePage(page=3) applied = true, want false")
	}
	got = readRun(t, db, 1)
	if got.CurrentPage != 3 || got.SuccessCount != 9 || got.SkippedCount != 6 || got.FailedCount != 7 {
		t.Fatalf("replay mutated run: %+v", got)
	}
}

// testD10G02ConcurrentDuplicateDelivery verifies the atomicity the SQL guard
// provides: two simultaneous CompletePage(page=3) calls for the same run
// serialize on the one connection, and exactly one UPDATE matches the
// current_page=page-1 predicate — the other must report applied=false and the
// counts advance exactly once.
func testD10G02ConcurrentDuplicateDelivery(t *testing.T) {
	db, svc, _ := newFixtureSingleConn(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 2, 0, 0, 0, 0, "")

	type result struct {
		applied bool
		err     error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			applied, err := svc.CompletePage(ctx, 1, 3, 1, 0, 0, 0)
			results[i] = result{applied: applied, err: err}
		}(i)
	}
	wg.Wait()

	appliedCount := 0
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("concurrent call %d error = %v", i, r.err)
		}
		if r.applied {
			appliedCount++
		}
	}
	if appliedCount != 1 {
		t.Fatalf("applied count = %d, want exactly 1 (duplicate delivery must not double-apply)", appliedCount)
	}
	got := readRun(t, db, 1)
	if got.CurrentPage != 3 || got.SuccessCount != 1 {
		t.Fatalf("run after concurrent delivery = %+v, want current_page=3 success=1", got)
	}
}

// testD10G02OutOfOrderPageSkipped verifies that a page completing while an
// earlier page is still outstanding does not match the current_page=page-1
// guard and leaves the run untouched.
func testD10G02OutOfOrderPageSkipped(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 2, 0, 0, 0, 0, "")

	applied, err := svc.CompletePage(ctx, 1, 4, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("out-of-order CompletePage(page=4) applied = true, want false")
	}
	got := readRun(t, db, 1)
	if got.CurrentPage != 2 || got.SuccessCount != 0 || got.SkippedCount != 0 || got.FailedCount != 0 {
		t.Fatalf("out-of-order page mutated run: %+v", got)
	}
}

// testD10G02DoneNotRewoundByLatePage verifies the terminal-state half of G02:
// a late completion callback for an earlier page, arriving after the run
// reached done, must not rewind status or counters (the status=running guard).
func testD10G02DoneNotRewoundByLatePage(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Done, 5, 5, 10, 0, 0, "")

	applied, err := svc.CompletePage(ctx, 1, 2, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if applied {
		t.Fatal("CompletePage on done run applied = true, want false")
	}
	got := readRun(t, db, 1)
	if got.Status != int8(progress.Done) || got.CurrentPage != 5 || got.SuccessCount != 10 {
		t.Fatalf("done run was rewound: %+v", got)
	}
}

// testD10TerminalMarkFailedRunning verifies the guarded running→failed
// transition writes status and last_error in one conditional UPDATE.
func testD10TerminalMarkFailedRunning(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 0, 0, 0, 0, 0, "")

	applied, err := svc.MarkFailed(ctx, 1, "timeout")
	if err != nil {
		t.Fatalf("MarkFailed() error = %v", err)
	}
	if !applied {
		t.Fatal("MarkFailed(running) applied = false, want true")
	}
	got := readRun(t, db, 1)
	if got.Status != int8(progress.Failed) || !got.LastError.Valid || got.LastError.String != "timeout" {
		t.Fatalf("run = %+v, want status=failed last_error=timeout", got)
	}
}

// testD10TerminalMarkFailedNotRewound verifies a late failure callback never
// rewinds any terminal state back to failed (v11「终态保护」).
func testD10TerminalMarkFailedNotRewound(t *testing.T) {
	for _, st := range []progress.Status{progress.Done, progress.Failed, progress.Cancelled} {
		t.Run(st.String(), func(t *testing.T) {
			db, svc, _ := newFixture(t)
			ctx := context.Background()
			seedRun(t, db, 1, 10, st, 0, 0, 0, 0, 0, "old")

			applied, err := svc.MarkFailed(ctx, 1, "late")
			if err != nil {
				t.Fatalf("MarkFailed() error = %v", err)
			}
			if applied {
				t.Fatalf("MarkFailed(%s) applied = true, want false", st)
			}
			got := readRun(t, db, 1)
			if got.Status != int8(st) || !got.LastError.Valid || got.LastError.String != "old" {
				t.Fatalf("terminal %s run was rewound: %+v", st, got)
			}
		})
	}
}

// testD10TerminalRecordTransientError verifies the retryable-error path: the
// message lands in last_error while status and current_page stay running (v11
// recordTransientError).
func testD10TerminalRecordTransientError(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 2, 0, 0, 0, 0, "")

	applied, err := svc.RecordTransientError(ctx, 1, "server error")
	if err != nil {
		t.Fatalf("RecordTransientError() error = %v", err)
	}
	if !applied {
		t.Fatal("RecordTransientError(running) applied = false, want true")
	}
	got := readRun(t, db, 1)
	if got.Status != int8(progress.Running) || got.CurrentPage != 2 || !got.LastError.Valid || got.LastError.String != "server error" {
		t.Fatalf("run = %+v, want running/2/server error", got)
	}
}

// testD10TerminalRecordTransientErrorIgnored verifies the status=running guard
// drops a late transient error for a terminal run.
func testD10TerminalRecordTransientErrorIgnored(t *testing.T) {
	for _, st := range []progress.Status{progress.Done, progress.Failed, progress.Cancelled} {
		t.Run(st.String(), func(t *testing.T) {
			db, svc, _ := newFixture(t)
			ctx := context.Background()
			seedRun(t, db, 1, 10, st, 0, 0, 0, 0, 0, "old")

			applied, err := svc.RecordTransientError(ctx, 1, "late")
			if err != nil {
				t.Fatalf("RecordTransientError() error = %v", err)
			}
			if applied {
				t.Fatalf("RecordTransientError(%s) applied = true, want false", st)
			}
			got := readRun(t, db, 1)
			if got.Status != int8(st) || !got.LastError.Valid || got.LastError.String != "old" {
				t.Fatalf("terminal %s run last_error changed: %+v", st, got)
			}
		})
	}
}

// testD10SetTotalPagesThenFinalPageDone verifies the total_pages wiring feeds
// the CompletePage CASE: once total_pages is learned, completing the final page
// flips status to done via the conditional UPDATE.
func testD10SetTotalPagesThenFinalPageDone(t *testing.T) {
	db, svc, repo := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 4, 0, 0, 0, 0, "")

	if err := svc.SetTotalPages(ctx, 1, 5); err != nil {
		t.Fatalf("SetTotalPages() error = %v", err)
	}
	if got := readRun(t, db, 1); got.TotalPages != 5 {
		t.Fatalf("total_pages = %d, want 5", got.TotalPages)
	}

	// Drive the adapter directly (not the service) so the post-update status
	// return value is exercised — the service drops it, but the Repository
	// contract promises it for the Metrics caller.
	applied, status, err := repo.CompletePage(ctx, 1, 5, 1, 0, 0, 0)
	if err != nil {
		t.Fatalf("CompletePage() error = %v", err)
	}
	if !applied || status != progress.Done {
		t.Fatalf("CompletePage(final) = (applied=%v, status=%v), want (true, done)", applied, status)
	}
	if got := readRun(t, db, 1); got.Status != int8(progress.Done) {
		t.Fatalf("status = %d, want done", got.Status)
	}
}

// testD10StatusNotFoundMapsErr verifies the adapter maps GORM's not-found to
// progress.ErrNotFound, which the service turns into IsCancelled=false.
func testD10StatusNotFoundMapsErr(t *testing.T) {
	db, svc, repo := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Running, 0, 0, 0, 0, 0, "")

	if _, err := repo.Status(ctx, 999); !errors.Is(err, progress.ErrNotFound) {
		t.Fatalf("Status(999) err = %v, want progress.ErrNotFound", err)
	}
	got, err := svc.IsCancelled(ctx, 999)
	if err != nil {
		t.Fatalf("IsCancelled(999) error = %v", err)
	}
	if got {
		t.Fatal("IsCancelled(missing) = true, want false")
	}
}

// testD10IsCancelledReflectsStatus verifies the isCancelled wiring reads the
// real status column through the adapter.
func testD10IsCancelledReflectsStatus(t *testing.T) {
	db, svc, _ := newFixture(t)
	ctx := context.Background()
	seedRun(t, db, 1, 10, progress.Cancelled, 0, 0, 0, 0, 0, "")
	seedRun(t, db, 2, 10, progress.Running, 0, 0, 0, 0, 0, "")

	cancelled, err := svc.IsCancelled(ctx, 1)
	if err != nil || !cancelled {
		t.Fatalf("IsCancelled(cancelled) = (%v, %v), want (true, nil)", cancelled, err)
	}
	running, err := svc.IsCancelled(ctx, 2)
	if err != nil || running {
		t.Fatalf("IsCancelled(running) = (%v, %v), want (false, nil)", running, err)
	}
}
