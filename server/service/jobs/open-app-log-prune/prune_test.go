package openapplogprune

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openLogDB opens a temp-file SQLite database with only the open_app_log table
// (mirroring the v11 migration 20260920000102_create_open_app_log_table.php).
// The table has no updated_at column on purpose: open_app_log is append-only,
// and the DELETE under test never writes one.
func openLogDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "open_app_log.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		CREATE TABLE open_app_log (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			app_id      INTEGER NOT NULL,
			app_key     TEXT NOT NULL,
			method      TEXT NOT NULL,
			path        TEXT NOT NULL,
			status_code INTEGER NOT NULL,
			ip          TEXT NOT NULL,
			created_at  DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create open_app_log: %v", err)
	}
	return db
}

// logRow is the local GORM row shape for seeding synthetic open_app_log rows.
// It mirrors the v11 column set; the handler never touches this type (the
// DELETE runs inside service/openapp/logging), it exists only to seed rows.
type logRow struct {
	ID         uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	AppID      uint64    `gorm:"column:app_id"`
	AppKey     string    `gorm:"column:app_key"`
	Method     string    `gorm:"column:method"`
	Path       string    `gorm:"column:path"`
	StatusCode uint16    `gorm:"column:status_code"`
	IP         string    `gorm:"column:ip"`
	CreatedAt  time.Time `gorm:"column:created_at"`
}

func (logRow) TableName() string { return "open_app_log" }

func insertLog(t *testing.T, db *gorm.DB, appID uint64, createdAt time.Time) {
	t.Helper()
	if err := db.Create(&logRow{AppID: appID, AppKey: "k", Method: "GET", Path: "/", StatusCode: 200, IP: "127.0.0.1", CreatedAt: createdAt}).Error; err != nil {
		t.Fatalf("insert open_app_log: %v", err)
	}
}

func countLogRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM open_app_log").Scan(&n).Error; err != nil {
		t.Fatalf("count open_app_log: %v", err)
	}
	return n
}

// ---- option resolution ----

func TestResolveDaysOmittedUsesDefault(t *testing.T) {
	for _, raw := range []string{"", "   "} {
		got, err := ResolveDays(raw)
		if err != nil {
			t.Fatalf("ResolveDays(%q) = %v, want nil", raw, err)
		}
		if got != DefaultDays {
			t.Fatalf("ResolveDays(%q) = %d, want %d", raw, got, DefaultDays)
		}
	}
}

func TestResolveDaysExplicit(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"0", 0},
		{"1", 1},
		{"30", 30},
		{"90", 90},
		{"3650", 3650},
		{" 30 ", 30}, // surrounding whitespace tolerated
	}
	for _, c := range cases {
		got, err := ResolveDays(c.raw)
		if err != nil {
			t.Fatalf("ResolveDays(%q) = %v, want nil", c.raw, err)
		}
		if got != c.want {
			t.Fatalf("ResolveDays(%q) = %d, want %d", c.raw, got, c.want)
		}
	}
}

func TestResolveDaysInvalid(t *testing.T) {
	cases := []string{"abc", "-1", "3651", "99999", "1.5", "0x10"}
	for _, raw := range cases {
		if _, err := ResolveDays(raw); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("ResolveDays(%q) err = %v, want ErrInvalidDays", raw, err)
		}
	}
}

// ---- run: skip (--days=0) ----

func TestRunDaysZeroSkips(t *testing.T) {
	db := openLogDB(t)
	insertLog(t, db, 1, time.Now().Add(-100*24*time.Hour))
	insertLog(t, db, 2, time.Now())

	out, err := NewHandler(db).Run(context.Background(), 0)
	if err != nil {
		t.Fatalf("Run(0) = %v, want nil", err)
	}
	if out != "保留天数为 0，跳过清理" {
		t.Fatalf("Run(0) output = %q, want skip message", out)
	}
	if got := countLogRows(t, db); got != 2 {
		t.Fatalf("rows after Run(0) = %d, want 2 (nothing deleted)", got)
	}
}

// ---- run: delete over-age rows ----

func TestRunDeletesOverAgeRows(t *testing.T) {
	db := openLogDB(t)
	now := time.Now()
	insertLog(t, db, 1, now.Add(-100*24*time.Hour)) // older than 90 days → deleted
	insertLog(t, db, 2, now.Add(-100*24*time.Hour)) // older than 90 days → deleted
	insertLog(t, db, 3, now.Add(-time.Hour))        // inside window → survives

	out, err := NewHandler(db).Run(context.Background(), 90)
	if err != nil {
		t.Fatalf("Run(90) = %v", err)
	}
	if out != "已清理 2 条超过 90 天的应用调用流水" {
		t.Fatalf("Run(90) output = %q, want deletion count message", out)
	}
	if got := countLogRows(t, db); got != 1 {
		t.Fatalf("rows after Run(90) = %d, want 1 (only the fresh row)", got)
	}
}

// TestRunIdempotentRepeat locks the scheduler re-run contract: a second pass
// over an already-pruned table deletes zero further rows and reports 0, never
// a negative or fabricated count.
func TestRunIdempotentRepeat(t *testing.T) {
	db := openLogDB(t)
	insertLog(t, db, 1, time.Now().Add(-100*24*time.Hour))
	insertLog(t, db, 2, time.Now().Add(-time.Hour))

	h := NewHandler(db)

	first, err := h.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run(1) first = %v", err)
	}
	if first != "已清理 1 条超过 1 天的应用调用流水" {
		t.Fatalf("Run(1) first output = %q", first)
	}

	second, err := h.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run(1) second = %v", err)
	}
	if second != "已清理 0 条超过 1 天的应用调用流水" {
		t.Fatalf("Run(1) second output = %q, want 0 deleted", second)
	}
	if got := countLogRows(t, db); got != 1 {
		t.Fatalf("rows after two passes = %d, want 1 (only the fresh row)", got)
	}
}

// ---- run: fail-closed paths ----

func TestRunInvalidDaysFails(t *testing.T) {
	db := openLogDB(t)
	insertLog(t, db, 1, time.Now().Add(-100*24*time.Hour))

	// Direct out-of-range days (bypassing ResolveDays) must still fail closed:
	// the command body re-validates the bounds.
	if _, err := NewHandler(db).Run(context.Background(), -1); err == nil {
		t.Fatal("Run(-1) err = nil, want a non-nil error (→ exit 1)")
	}
	if _, err := NewHandler(db).Run(context.Background(), MaxDays+1); err == nil {
		t.Fatalf("Run(%d) err = nil, want a non-nil error", MaxDays+1)
	}
	if got := countLogRows(t, db); got != 1 {
		t.Fatalf("rows after invalid Run = %d, want 1 (error must not delete)", got)
	}
}

func TestRunMissingDependencyFailsClosed(t *testing.T) {
	if out, err := NewHandler(nil).Run(context.Background(), 90); err == nil {
		t.Fatalf("Run(nil db) = (%q, nil), want a non-nil error (fail-closed)", out)
	}
}

func TestRunPropagatesStoreErrors(t *testing.T) {
	db := openLogDB(t)
	insertLog(t, db, 1, time.Now().Add(-100*24*time.Hour))
	if err := db.Exec("DROP TABLE open_app_log").Error; err != nil {
		t.Fatalf("drop open_app_log: %v", err)
	}

	out, err := NewHandler(db).Run(context.Background(), 90)
	if err == nil {
		t.Fatalf("Run store error = (%q, nil), want the raw DB error (fail-closed, no fake success)", out)
	}
	if errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Run store error = %v, must not be rewritten into ErrInvalidDays", err)
	}
}

// TestD17 is the D17 domain acceptance entry for the open-app-log:prune command
// layer (docs/AGENTS.md requires a TestDxx entry per slice). It locks the G07
// command assertions from 17-open.md / cases.tsv at the command level — the
// same two assertions the already-delivered D17 command body (service/openapp/
// logging) locks at the body level, exercised here through option resolution
// and output rendering:
//
//  1. open-app-log:prune --days=0 skips (deletes nothing, exit 0);
//  2. open-app-log:prune --days=-1 returns a non-nil error (exit code 1) and
//     deletes nothing.
func TestD17(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/prune_days_zero_skips", func(t *testing.T) {
		db := openLogDB(t)
		insertLog(t, db, 1, time.Now().Add(-100*24*time.Hour))
		insertLog(t, db, 2, time.Now().Add(-time.Hour))

		days, err := ResolveDays("0")
		if err != nil {
			t.Fatalf("ResolveDays(\"0\") = %v", err)
		}
		out, err := NewHandler(db).Run(ctx, days)
		if err != nil {
			t.Fatalf("Run(0) = %v, want nil (exit 0)", err)
		}
		if out != "保留天数为 0，跳过清理" {
			t.Fatalf("Run(0) output = %q", out)
		}
		if got := countLogRows(t, db); got != 2 {
			t.Fatalf("rows after Run(0) = %d, want 2 (no delete)", got)
		}
	})

	t.Run("G07/prune_days_negative_exit_1", func(t *testing.T) {
		db := openLogDB(t)
		insertLog(t, db, 1, time.Now().Add(-100*24*time.Hour))
		insertLog(t, db, 2, time.Now().Add(-time.Hour))

		if _, err := ResolveDays("-1"); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("ResolveDays(\"-1\") err = %v, want ErrInvalidDays (exit 1)", err)
		}
		// Even if the caller bypasses option resolution, Run itself fails closed.
		if out, err := NewHandler(db).Run(ctx, -1); err == nil {
			t.Fatalf("Run(-1) = (%q, nil), want non-nil (exit 1)", out)
		}
		if got := countLogRows(t, db); got != 2 {
			t.Fatalf("rows after --days=-1 = %d, want 2 (error must not delete)", got)
		}
	})
}
