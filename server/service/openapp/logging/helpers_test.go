package logging

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---- fakes ----

// memBuffer is the in-memory CounterBuffer stand-in for the write side. It
// accumulates member => count exactly like CounterBuffer.Incr would, so LogCall
// and the Flusher can be exercised without Valkey.
type memBuffer struct {
	mu     sync.Mutex
	counts map[string]uint32
	err    error
}

func newMemBuffer() *memBuffer { return &memBuffer{counts: map[string]uint32{}} }

func (b *memBuffer) Incr(_ context.Context, member string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	b.counts[member] += by
	return nil
}

func (b *memBuffer) member(m string) uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counts[m]
}

// drain snapshots the member=>count map in the shape the Flusher consumes
// (member => field => count), without consuming the buffer.
func (b *memBuffer) drain() map[string]map[string]uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := make(map[string]map[string]uint32, len(b.counts))
	for m, c := range b.counts {
		rows[m] = map[string]uint32{FieldCount: c}
	}
	return rows
}

// memUsage is the in-memory UsageSource stand-in: a fixed (app_id, ymd) →
// usage map with an optional injected error.
type memUsage struct {
	mu   sync.Mutex
	vals map[usageKey]Usage
	err  error
}

type usageKey struct {
	appID uint64
	ymd   int
}

func newMemUsage() *memUsage { return &memUsage{vals: map[usageKey]Usage{}} }

func (m *memUsage) set(appID uint64, ymd int, u Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vals[usageKey{appID: appID, ymd: ymd}] = u
}

func (m *memUsage) UsageOn(_ context.Context, appID uint64, ymd int) (Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return Usage{}, m.err
	}
	return m.vals[usageKey{appID: appID, ymd: ymd}], nil
}

// ---- sqlite helpers ----

// openSQLite opens a temp-file SQLite database with a shared busy timeout so
// concurrent writes (and OnConflict upserts) behave deterministically.
func openSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "logging.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	return db
}

// openLogDB opens a SQLite database with only the open_app_log table. The
// table has no updated_at column on purpose: any flush that tried to write one
// would fail, locking the append-only contract.
func openLogDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openSQLite(t)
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

// openQuotaDB opens a SQLite database with open_app (ids only) and
// open_app_quota_daily (with the uk_app_id_date unique index), for the archive
// tests.
func openQuotaDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openSQLite(t)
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

func readQuotaRows(t *testing.T, db *gorm.DB) []quotaDailyRow {
	t.Helper()
	var rows []quotaDailyRow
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
