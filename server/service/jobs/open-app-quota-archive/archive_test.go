package openappquotaarchive

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/logging"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openQuotaDB opens a temp-file SQLite database with only the open_app (ids)
// and open_app_quota_daily tables (mirroring the v11 migrations
// 20260920000301_create_open_app_quota_daily_table.php and the open_app table).
// The unique (app_id, date) index is required for the ON CONFLICT upsert the
// archiver performs.
func openQuotaDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "open_app_quota_daily.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		CREATE TABLE open_app (
			id INTEGER PRIMARY KEY AUTOINCREMENT
		)
	`).Error; err != nil {
		t.Fatalf("create open_app: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE open_app_quota_daily (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			app_id     INTEGER NOT NULL,
			date       INTEGER NOT NULL,
			used       INTEGER NOT NULL DEFAULT 0,
			rejected   INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME,
			updated_at DATETIME,
			UNIQUE (app_id, date)
		)
	`).Error; err != nil {
		t.Fatalf("create open_app_quota_daily: %v", err)
	}
	return db
}

// seedApps inserts synthetic open_app rows and returns their ids (1-based).
func seedApps(t *testing.T, db *gorm.DB, n int) []uint64 {
	t.Helper()
	ids := make([]uint64, 0, n)
	for i := 0; i < n; i++ {
		if err := db.Exec(`INSERT INTO open_app (id) VALUES (NULL)`).Error; err != nil {
			t.Fatalf("insert open_app: %v", err)
		}
	}
	if err := db.Table("open_app").Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatalf("pluck open_app ids: %v", err)
	}
	return ids
}

// quotaRow is the local read shape for open_app_quota_daily assertions. It
// mirrors the v11 column set; the handler never touches this type (the upsert
// runs inside service/openapp/logging), it exists only to read back rows.
type quotaRow struct {
	ID       uint64 `gorm:"column:id"`
	AppID    uint64 `gorm:"column:app_id"`
	Date     int    `gorm:"column:date"`
	Used     uint32 `gorm:"column:used"`
	Rejected uint32 `gorm:"column:rejected"`
}

func (quotaRow) TableName() string { return "open_app_quota_daily" }

func readQuotaRows(t *testing.T, db *gorm.DB) []quotaRow {
	t.Helper()
	var rows []quotaRow
	if err := db.Order("app_id, date").Find(&rows).Error; err != nil {
		t.Fatalf("find open_app_quota_daily: %v", err)
	}
	return rows
}

func countQuotaRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM open_app_quota_daily").Scan(&n).Error; err != nil {
		t.Fatalf("count open_app_quota_daily: %v", err)
	}
	return n
}

// memUsage is the in-memory logging.UsageSource stand-in: a single flat snapshot
// value returned for every (app_id, ymd) query, with an optional injected
// error. A flat value is sufficient here because the command layer's assertions
// (output shape, idempotent overwrite, fail-closed) do not depend on per-app or
// per-day variance; the Ymd window and per-row overwrite are already locked by
// service/openapp/logging's own tests.
type memUsage struct {
	mu  sync.Mutex
	val logging.Usage
	err error
}

func newMemUsage() *memUsage { return &memUsage{} }

func (m *memUsage) set(u logging.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.val = u
}

func (m *memUsage) UsageOn(_ context.Context, _ uint64, _ int) (logging.Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return logging.Usage{}, m.err
	}
	return m.val, nil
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
		{"1", 1},
		{"2", 2},
		{"30", 30},
		{"31", 31},
		{" 2 ", 2}, // surrounding whitespace tolerated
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
	// 0 is invalid for archive (unlike prune): days<=0 would archive nothing
	// yet "succeed", a silent no-op the command must reject.
	cases := []string{"0", "-1", "abc", "32", "100", "1.5", "0x10"}
	for _, raw := range cases {
		if _, err := ResolveDays(raw); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("ResolveDays(%q) err = %v, want ErrInvalidDays", raw, err)
		}
	}
}

// ---- run: archive + render ----

func TestRunArchivesAndRendersOutput(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 2)
	usage := newMemUsage()
	usage.set(logging.Usage{Used: 10, Rejected: 2})

	out, err := NewHandler(db, usage).Run(context.Background(), 2)
	if err != nil {
		t.Fatalf("Run(2) = %v, want nil", err)
	}
	if out != "已归档 2 天 x 2 个应用，共 4 行" {
		t.Fatalf("Run(2) output = %q, want the v11 archive summary", out)
	}
	if got := countQuotaRows(t, db); got != 4 {
		t.Fatalf("rows after Run(2) = %d, want 4 (2 apps x 2 days)", got)
	}
}

func TestRunOverwriteNotAccumulate(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 2)
	usage := newMemUsage()
	usage.set(logging.Usage{Used: 10, Rejected: 2})
	h := NewHandler(db, usage)

	if _, err := h.Run(context.Background(), 2); err != nil {
		t.Fatalf("Run pass 1: %v", err)
	}
	if _, err := h.Run(context.Background(), 2); err != nil {
		t.Fatalf("Run pass 2: %v", err)
	}
	if got := countQuotaRows(t, db); got != 4 {
		t.Fatalf("rows after two passes = %d, want 4 (overwrite, not accumulate)", got)
	}
	for _, r := range readQuotaRows(t, db) {
		if r.Used != 10 || r.Rejected != 2 {
			t.Fatalf("row (app=%d,date=%d) = %d/%d, want 10/2 (idempotent overwrite)",
				r.AppID, r.Date, r.Used, r.Rejected)
		}
	}

	// The live counter grew between passes (e.g. "today" still accruing) — the
	// next archive overwrites with the newer snapshot, not the sum.
	usage.set(logging.Usage{Used: 11, Rejected: 3})
	if _, err := h.Run(context.Background(), 2); err != nil {
		t.Fatalf("Run pass 3: %v", err)
	}
	if got := countQuotaRows(t, db); got != 4 {
		t.Fatalf("rows after pass 3 = %d, want 4 (still one row per app/day)", got)
	}
	for _, r := range readQuotaRows(t, db) {
		if r.Used != 11 || r.Rejected != 3 {
			t.Fatalf("row (app=%d,date=%d) = %d/%d, want 11/3 (overwrite, not accumulate)",
				r.AppID, r.Date, r.Used, r.Rejected)
		}
	}
}

func TestRunEmptyAppList(t *testing.T) {
	db := openQuotaDB(t) // open_app created but empty
	out, err := NewHandler(db, newMemUsage()).Run(context.Background(), 2)
	if err != nil {
		t.Fatalf("Run(2, empty apps) = %v, want nil", err)
	}
	if out != "已归档 2 天 x 0 个应用，共 0 行" {
		t.Fatalf("Run(2, empty apps) output = %q", out)
	}
	if got := countQuotaRows(t, db); got != 0 {
		t.Fatalf("rows after empty-app Run = %d, want 0", got)
	}
}

// ---- run: fail-closed paths ----

func TestRunInvalidDaysFails(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 1)
	h := NewHandler(db, newMemUsage())

	// Direct out-of-range days (bypassing ResolveDays) must still fail closed:
	// the command body re-validates the bounds.
	for _, days := range []int{0, -1, MaxDays + 1, 100} {
		if out, err := h.Run(context.Background(), days); err == nil {
			t.Fatalf("Run(%d) = (%q, nil), want a non-nil error (→ exit 1)", days, out)
		}
	}
	if got := countQuotaRows(t, db); got != 0 {
		t.Fatalf("rows after invalid Run = %d, want 0 (error must not write)", got)
	}
}

func TestRunMissingDependencyFailsClosed(t *testing.T) {
	usage := newMemUsage()
	if out, err := NewHandler(nil, usage).Run(context.Background(), 2); err == nil {
		t.Fatalf("Run(nil db) = (%q, nil), want a non-nil error (fail-closed)", out)
	}
	db := openQuotaDB(t)
	if out, err := NewHandler(db, nil).Run(context.Background(), 2); err == nil {
		t.Fatalf("Run(nil usage) = (%q, nil), want a non-nil error (fail-closed)", out)
	}
}

func TestRunUsageErrorPropagates(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 1)
	usage := newMemUsage()
	usage.err = errors.New("valkey down")

	out, err := NewHandler(db, usage).Run(context.Background(), 2)
	if err == nil {
		t.Fatalf("Run(usage error) = (%q, nil), want the raw usage error (no fake success)", out)
	}
	if errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Run(usage error) = %v, must not be rewritten into ErrInvalidDays", err)
	}
	// A usage read failure must abort before any row is written (fail-closed).
	if got := countQuotaRows(t, db); got != 0 {
		t.Fatalf("rows after usage error = %d, want 0 (no partial write)", got)
	}
}

func TestRunPropagatesStoreErrors(t *testing.T) {
	db := openQuotaDB(t)
	seedApps(t, db, 1)
	if err := db.Exec("DROP TABLE open_app_quota_daily").Error; err != nil {
		t.Fatalf("drop open_app_quota_daily: %v", err)
	}

	out, err := NewHandler(db, newMemUsage()).Run(context.Background(), 2)
	if err == nil {
		t.Fatalf("Run(store error) = (%q, nil), want the raw DB error (fail-closed, no fake success)", out)
	}
	if errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Run(store error) = %v, must not be rewritten into ErrInvalidDays", err)
	}
}

// TestD17 is the D17 domain acceptance entry for the open-app-quota:archive
// command layer (docs/AGENTS.md requires a TestDxx entry per slice). It locks
// the G07 command assertion from 17-open.md / cases.tsv at the command level —
// the same assertion the already-delivered D17 command body
// (service/openapp/logging) locks at the body level, exercised here through
// option resolution and output rendering:
//
//	open-app-quota:archive --days=2 run twice overwrites the same
//	(app_id, date) rows (idempotent), never accumulating used/rejected.
func TestD17(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/archive_overwrite_not_accumulate", func(t *testing.T) {
		db := openQuotaDB(t)
		seedApps(t, db, 2)
		usage := newMemUsage()
		usage.set(logging.Usage{Used: 10, Rejected: 2})
		h := NewHandler(db, usage)

		days, err := ResolveDays("2")
		if err != nil {
			t.Fatalf("ResolveDays(\"2\") = %v", err)
		}
		for i := 0; i < 2; i++ {
			out, err := h.Run(ctx, days)
			if err != nil {
				t.Fatalf("Run pass %d: %v", i+1, err)
			}
			if out != "已归档 2 天 x 2 个应用，共 4 行" {
				t.Fatalf("Run pass %d output = %q", i+1, out)
			}
		}
		if got := countQuotaRows(t, db); got != 4 {
			t.Fatalf("rows after two archives = %d, want 4 (overwrite, not accumulate)", got)
		}
		for _, r := range readQuotaRows(t, db) {
			if r.Used != 10 || r.Rejected != 2 {
				t.Fatalf("(app=%d,date=%d) = %d/%d, want 10/2 (idempotent overwrite)",
					r.AppID, r.Date, r.Used, r.Rejected)
			}
		}
	})

	t.Run("G07/archive_days_zero_and_negative_exit_1", func(t *testing.T) {
		db := openQuotaDB(t)
		seedApps(t, db, 1)
		h := NewHandler(db, newMemUsage())

		// --days=0 (and -1) are invalid for archive: they would archive nothing
		// yet exit 0, a silent no-op the command must reject with a non-nil
		// error (exit code 1).
		if _, err := ResolveDays("0"); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("ResolveDays(\"0\") err = %v, want ErrInvalidDays (exit 1)", err)
		}
		if _, err := ResolveDays("-1"); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("ResolveDays(\"-1\") err = %v, want ErrInvalidDays (exit 1)", err)
		}
		// Even if the caller bypasses option resolution, Run itself fails closed.
		for _, days := range []int{0, -1} {
			if out, err := h.Run(ctx, days); err == nil {
				t.Fatalf("Run(%d) = (%q, nil), want non-nil (exit 1)", days, out)
			}
		}
		if got := countQuotaRows(t, db); got != 0 {
			t.Fatalf("rows after invalid --days = %d, want 0 (error must not write)", got)
		}
	})
}
