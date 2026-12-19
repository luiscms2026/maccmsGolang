package cjhistoryprune

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedNow is the wall clock the tests pin the cutoff to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// openCJHistoryDB opens a temp-file SQLite database with only the cj_history
// table (md5 char(32) PK, created_at datetime), mirroring the v11 migration.
// The table has no soft-delete column on purpose: a prune that tried a soft
// delete would fail, locking the hard-DELETE contract.
func openCJHistoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cj_history.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	if err := db.Exec(`
		CREATE TABLE cj_history (
			md5        CHAR(32) PRIMARY KEY,
			created_at DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create cj_history: %v", err)
	}
	return db
}

func newTestPruner(db *gorm.DB) *Pruner {
	p := NewPruner(db)
	p.now = func() time.Time { return fixedNow }
	return p
}

func insertHistory(t *testing.T, db *gorm.DB, md5 string, createdAt time.Time) {
	t.Helper()
	if err := db.Create(&cjHistoryRow{Md5: md5, CreatedAt: createdAt}).Error; err != nil {
		t.Fatalf("insert cj_history %q: %v", md5, err)
	}
}

func countHistory(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM cj_history").Scan(&n).Error; err != nil {
		t.Fatalf("count cj_history: %v", err)
	}
	return n
}

func readHistoryMD5s(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var md5s []string
	if err := db.Table("cj_history").Order("md5").Pluck("md5", &md5s).Error; err != nil {
		t.Fatalf("pluck cj_history md5: %v", err)
	}
	sort.Strings(md5s)
	return md5s
}

// TestPruneDeletesOnlyOverAgeRows locks the created_at cutoff contract: rows
// strictly older than now-days*86400s are deleted, rows exactly at the cutoff
// and inside the window survive. The comparison is strict (<, not <=), matching
// v11 `where('created_at', '<', threshold)`.
func TestPruneDeletesOnlyOverAgeRows(t *testing.T) {
	ctx := context.Background()
	db := openCJHistoryDB(t)

	insertHistory(t, db, "old-a", fixedNow.Add(-3*24*time.Hour))           // older than 2 days → deleted
	insertHistory(t, db, "old-b", fixedNow.Add(-2*24*time.Hour-time.Hour)) // older than 2 days → deleted
	insertHistory(t, db, "boundary", fixedNow.Add(-2*24*time.Hour))        // exactly the cutoff → survives
	insertHistory(t, db, "fresh", fixedNow.Add(-time.Hour))                // inside window → survives

	res, err := newTestPruner(db).Prune(ctx, 2)
	if err != nil {
		t.Fatalf("Prune(2) = %v, want nil", err)
	}
	if res.Deleted != 2 {
		t.Fatalf("Prune(2) Deleted = %d, want 2", res.Deleted)
	}

	md5s := readHistoryMD5s(t, db)
	want := []string{"boundary", "fresh"}
	if len(md5s) != len(want) {
		t.Fatalf("cj_history after Prune(2) = %v, want %v", md5s, want)
	}
	for i := range want {
		if md5s[i] != want[i] {
			t.Fatalf("cj_history after Prune(2) = %v, want %v", md5s, want)
		}
	}
}

// TestPruneDaysOutOfRangeErrors locks the validation bounds: zero, negative and
// over-large days (including the acceptance-style 99999) must return
// ErrInvalidDays and must not mutate the table. v11 CjHistoryPrune rejects 0 —
// there is no "0 = skip" contract for this command, unlike notify:prune.
func TestPruneDaysOutOfRangeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		days int
	}{
		{"zero", 0},
		{"negative", -1},
		{"above_max", RetainDaysMax + 1},
		{"acceptance_99999", 99999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := openCJHistoryDB(t)
			insertHistory(t, db, "row-a", fixedNow.Add(-30*24*time.Hour))
			insertHistory(t, db, "row-b", fixedNow)

			res, err := newTestPruner(db).Prune(ctx, c.days)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", c.days, err)
			}
			if res != (Result{}) {
				t.Fatalf("Prune(%d) res = %+v, want zero Result", c.days, res)
			}
			if n := countHistory(t, db); n != 2 {
				t.Fatalf("Prune(%d) must not delete: rows=%d, want 2", c.days, n)
			}
		})
	}
}

// TestPruneDaysZeroExitCodeContract documents the v11 "--days=0 非 0 退出且不删"
// acceptance contract for THIS command: unlike notify:prune, cj:history-prune
// has no 0 = skip semantics, so 0 is rejected with a non-nil error (which the
// 16-jobs command layer maps to a non-zero exit code) and deletes nothing.
func TestPruneDaysZeroExitCodeContract(t *testing.T) {
	db := openCJHistoryDB(t)
	insertHistory(t, db, "row-a", fixedNow.Add(-30*24*time.Hour))

	_, err := newTestPruner(db).Prune(context.Background(), 0)
	if err == nil {
		t.Fatal("Prune(0) err = nil, want a non-nil error (→ non-zero exit code)")
	}
	if n := countHistory(t, db); n != 1 {
		t.Fatal("Prune(0) must not delete any row")
	}
}

// TestPruneMissingDependency locks the wiring precondition: a nil db fails
// closed with errMissingDependency, never panics and never fabricates success.
func TestPruneMissingDependency(t *testing.T) {
	if _, err := NewPruner(nil).Prune(context.Background(), RetainDaysDefault); !errors.Is(err, errMissingDependency) {
		t.Fatalf("Prune(nil db) err = %v, want errMissingDependency", err)
	}
}

// TestPrunePropagatesStoreErrors pins the failure-path contract: a persistence
// error surfaces verbatim (never rewritten into ErrInvalidDays or a zero
// result), so a DB outage is a visible command failure, not a fake success. The
// table is dropped after seeding, so the DELETE fails with "no such table".
func TestPrunePropagatesStoreErrors(t *testing.T) {
	db := openCJHistoryDB(t)
	insertHistory(t, db, "row-a", fixedNow.Add(-30*24*time.Hour))
	if err := db.Exec("DROP TABLE cj_history").Error; err != nil {
		t.Fatalf("drop cj_history: %v", err)
	}

	_, err := newTestPruner(db).Prune(context.Background(), 90)
	if err == nil {
		t.Fatal("Prune store error = nil, want the raw DB error")
	}
	if errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune store error = %v, must not be rewritten into ErrInvalidDays", err)
	}
}

// TestPruneIdempotentRepeat locks the scheduler re-run contract: a second pass
// over an already-pruned table deletes zero further rows and reports
// Deleted=0, never a negative or fabricated count (at-least-once re-delivery of
// the daily task is harmless).
func TestPruneIdempotentRepeat(t *testing.T) {
	ctx := context.Background()
	db := openCJHistoryDB(t)
	insertHistory(t, db, "old-a", fixedNow.Add(-30*24*time.Hour))
	insertHistory(t, db, "fresh", fixedNow.Add(-time.Hour))

	p := newTestPruner(db)

	first, err := p.Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) first = %v", err)
	}
	if first.Deleted != 1 {
		t.Fatalf("Prune(1) first Deleted = %d, want 1", first.Deleted)
	}

	second, err := p.Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) second = %v", err)
	}
	if second.Deleted != 0 {
		t.Fatalf("Prune(1) second Deleted = %d, want 0 (idempotent re-run)", second.Deleted)
	}
	if md5s := readHistoryMD5s(t, db); len(md5s) != 1 || md5s[0] != "fresh" {
		t.Fatalf("cj_history after two passes = %v, want only [fresh]", md5s)
	}
}

// TestPruneRetainsNullCreatedAt pins the NULL created_at contract: a row whose
// created_at is NULL is never matched by `created_at < threshold` (NULL
// comparison is NULL, not true), so it survives — matching v11 where a NULL
// datetime is not deleted by the range predicate.
func TestPruneRetainsNullCreatedAt(t *testing.T) {
	db := openCJHistoryDB(t)
	if err := db.Exec(`INSERT INTO cj_history (md5, created_at) VALUES ('null-row', NULL)`).Error; err != nil {
		t.Fatalf("insert null created_at row: %v", err)
	}
	insertHistory(t, db, "old-a", fixedNow.Add(-30*24*time.Hour))

	res, err := newTestPruner(db).Prune(context.Background(), 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(1) Deleted = %d, want 1 (only the dated row)", res.Deleted)
	}
	md5s := readHistoryMD5s(t, db)
	if len(md5s) != 1 || md5s[0] != "null-row" {
		t.Fatalf("cj_history after Prune(1) = %v, want only [null-row]", md5s)
	}
}
