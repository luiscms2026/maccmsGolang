package statrollupday

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// captureLogger records every SQL statement gorm executes through Trace, so a
// test can assert on the real generated SQL (not just a constant). It embeds a
// silent logger to keep test output quiet.
type captureLogger struct {
	logger.Interface
	mu   sync.Mutex
	sqls []string
}

func (l *captureLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	sql, _ := fc()
	l.mu.Lock()
	l.sqls = append(l.sqls, sql)
	l.mu.Unlock()
}

// statRollupSchemaDDL is the SQLite double of the v11 stat_session / stat_pv /
// stat_event / stat_day tables, matching the ops-domain shapes (datetimes
// stored as TEXT; the GORM adapter compares against fixed-width "Y-m-d H:i:s"
// text, so the window works lexicographically against this double and a real
// MySQL DATETIME column alike). stat_session carries the issue-#1950
// `visitor_id` column (NOT NULL DEFAULT ”); stat_day carries the
// uk_bucket_date unique key that the DELETE+INSERT idempotent write relies on.
var statRollupSchemaDDL = []string{
	`CREATE TABLE stat_session (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		first_source TEXT,
		device_category TEXT,
		ip_truncated TEXT,
		visitor_id TEXT NOT NULL DEFAULT '',
		started_at TEXT,
		ended_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_session_id ON stat_session (session_id)`,
	`CREATE TABLE stat_pv (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		route TEXT NOT NULL,
		content_ref TEXT NOT NULL,
		created_at TEXT
	)`,
	`CREATE TABLE stat_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		event_name TEXT NOT NULL,
		properties TEXT,
		created_at TEXT
	)`,
	`CREATE TABLE stat_day (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		bucket_date TEXT NOT NULL,
		pv_count INTEGER NOT NULL DEFAULT 0,
		uv_count INTEGER NOT NULL DEFAULT 0,
		session_count INTEGER NOT NULL DEFAULT 0,
		bounce_session_count INTEGER NOT NULL DEFAULT 0,
		event_counts TEXT,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX uk_bucket_date ON stat_day (bucket_date)`,
}

// newTestDB opens a temp-file SQLite database (unique per test) with the
// synthetic schema.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "statrollupday.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range statRollupSchemaDDL {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func insertSession(t *testing.T, db *gorm.DB, sessionID, visitorID, startedAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, visitor_id, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sessionID, "direct", "desktop", "10.0.0.1", visitorID, startedAt, startedAt,
	).Error; err != nil {
		t.Fatalf("insert stat_session: %v", err)
	}
}

func insertPV(t *testing.T, db *gorm.DB, sessionID, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_pv (session_id, route, content_ref, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, "/", "", createdAt,
	).Error; err != nil {
		t.Fatalf("insert stat_pv: %v", err)
	}
}

func insertEvent(t *testing.T, db *gorm.DB, sessionID, eventName, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_event (session_id, event_name, properties, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, eventName, "{}", createdAt,
	).Error; err != nil {
		t.Fatalf("insert stat_event: %v", err)
	}
}

func countTableRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// statDayRow is the scan shape for asserting the persisted stat_day content.
type statDayRow struct {
	BucketDate         string `gorm:"column:bucket_date"`
	PVCount            int    `gorm:"column:pv_count"`
	UVCount            int    `gorm:"column:uv_count"`
	SessionCount       int    `gorm:"column:session_count"`
	BounceSessionCount int    `gorm:"column:bounce_session_count"`
	EventCounts        string `gorm:"column:event_counts"`
}

// TestGormStoreComputeMetrics locks the real SQL of the four aggregations over
// the SQLite double: window pv count, window session count + visitor_id UV,
// bounce via the correlated subquery, and event_name grouping.
func TestGormStoreComputeMetrics(t *testing.T) {
	db := newTestDB(t)
	insertSession(t, db, "s1", "v1", "2026-01-14 09:00:00")
	insertSession(t, db, "s2", "v1", "2026-01-14 10:00:00")
	insertSession(t, db, "s3", "v2", "2026-01-14 11:00:00")
	insertSession(t, db, "s4", "v3", "2026-01-15 00:30:00") // outside window
	insertPV(t, db, "s1", "2026-01-14 09:30:00")
	insertPV(t, db, "s1", "2026-01-14 10:30:00")
	insertPV(t, db, "s2", "2026-01-14 10:30:00")
	insertEvent(t, db, "s1", "ad_click", "2026-01-14 09:30:00")
	insertEvent(t, db, "s1", "ad_click", "2026-01-14 10:30:00")
	insertEvent(t, db, "s1", "ad_impression", "2026-01-14 11:30:00")

	store := NewGormStore(db)
	m, err := store.ComputeMetrics(context.Background(), "2026-01-14 00:00:00", "2026-01-15 00:00:00")
	if err != nil {
		t.Fatalf("ComputeMetrics: %v", err)
	}
	if m.PVCount != 3 {
		t.Fatalf("PVCount = %d, want 3", m.PVCount)
	}
	if m.SessionCount != 3 {
		t.Fatalf("SessionCount = %d, want 3", m.SessionCount)
	}
	if m.UVCount != 2 { // s1+s2 share v1, s3=v2
		t.Fatalf("UVCount = %d, want 2", m.UVCount)
	}
	if m.BounceSessionCount != 2 { // s2 (1 PV), s3 (0 PV); s1 (2 PV) not bounce
		t.Fatalf("BounceSessionCount = %d, want 2", m.BounceSessionCount)
	}
	if m.EventCounts["ad_click"] != 2 || m.EventCounts["ad_impression"] != 1 {
		t.Fatalf("EventCounts = %v, want ad_click=2 ad_impression=1", m.EventCounts)
	}
}

// TestGormStoreComputeMetricsIssue1950 locks the #1950 UV sensitivity anchors at
// the SQL level: two sessions sharing one ip_truncated+device_category but
// distinct non-empty visitor_id must count as two visitors (the old
// (ip_truncated, device_category) key would collapse them to one), and sessions
// whose visitor_id is ” must not count as visitors at all.
func TestGormStoreComputeMetricsIssue1950(t *testing.T) {
	t.Run("same_ip_device_distinct_visitor_uv_2", func(t *testing.T) {
		db := newTestDB(t)
		insertSession(t, db, "a", "visitor-a", "2026-10-01 09:00:00")
		insertSession(t, db, "b", "visitor-b", "2026-10-01 09:05:00")

		m, err := NewGormStore(db).ComputeMetrics(context.Background(), "2026-10-01 00:00:00", "2026-10-02 00:00:00")
		if err != nil {
			t.Fatalf("ComputeMetrics: %v", err)
		}
		if m.SessionCount != 2 {
			t.Fatalf("SessionCount = %d, want 2", m.SessionCount)
		}
		if m.UVCount != 2 {
			t.Fatalf("UVCount = %d, want 2 (distinct non-empty visitor_id)", m.UVCount)
		}
	})

	t.Run("all_empty_visitor_uv_0", func(t *testing.T) {
		db := newTestDB(t)
		insertSession(t, db, "a", "", "2026-10-02 09:00:00")
		insertSession(t, db, "b", "", "2026-10-02 09:05:00")

		m, err := NewGormStore(db).ComputeMetrics(context.Background(), "2026-10-02 00:00:00", "2026-10-03 00:00:00")
		if err != nil {
			t.Fatalf("ComputeMetrics: %v", err)
		}
		if m.SessionCount != 2 {
			t.Fatalf("SessionCount = %d, want 2", m.SessionCount)
		}
		if m.UVCount != 0 {
			t.Fatalf("UVCount = %d, want 0 (empty visitor_id is not a visitor)", m.UVCount)
		}
	})
}

// TestGormStoreSessionAggregationSQLShape guards the MySQL 8.4 compatibility
// regression: the session aggregation must use a single-table scan
// `COUNT(DISTINCT NULLIF(visitor_id, ”))`, never a derived table
// (`SELECT ... FROM (SELECT ...)`) without an alias — MySQL 8.4 rejects an
// unaliased derived table with ERROR 1248, while SQLite silently accepts it, so
// this difference is invisible to the SQLite double alone. The assertion on the
// generated SQL text pins both properties.
func TestGormStoreSessionAggregationSQLShape(t *testing.T) {
	db := newTestDB(t)
	cap := &captureLogger{Interface: logger.Default.LogMode(logger.Silent)}
	db = db.Session(&gorm.Session{Logger: cap})

	insertSession(t, db, "s1", "v1", "2026-01-14 09:00:00")
	if _, err := NewGormStore(db).ComputeMetrics(context.Background(), "2026-01-14 00:00:00", "2026-01-15 00:00:00"); err != nil {
		t.Fatalf("ComputeMetrics: %v", err)
	}

	var sessionSQL string
	for _, sql := range cap.sqls {
		if strings.Contains(sql, "stat_session") && strings.Contains(sql, "uv_count") {
			sessionSQL = sql
		}
	}
	if sessionSQL == "" {
		t.Fatalf("no session aggregation SQL captured; captured: %v", cap.sqls)
	}
	if !strings.Contains(sessionSQL, "COUNT(DISTINCT NULLIF(visitor_id, ''))") {
		t.Fatalf("session aggregation SQL lost the NULLIF visitor_id UV: %q", sessionSQL)
	}
	if strings.Contains(sessionSQL, "FROM (") {
		t.Fatalf("session aggregation SQL contains a derived table (no alias => MySQL 8.4 ERROR 1248): %q", sessionSQL)
	}
}

// TestGormStoreUpsertDayDeleteInsert locks the DELETE+INSERT idempotency at the
// SQL level: a second UpsertDay for the same bucket_date yields exactly one row
// with the second run's values.
func TestGormStoreUpsertDayDeleteInsert(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	first := Metrics{PVCount: 1, UVCount: 1, SessionCount: 1, BounceSessionCount: 1, EventCounts: map[string]int{"a": 1}}
	if err := store.UpsertDay(ctx, "2026-01-14", first); err != nil {
		t.Fatalf("first UpsertDay: %v", err)
	}
	second := Metrics{PVCount: 2, UVCount: 1, SessionCount: 1, BounceSessionCount: 0, EventCounts: map[string]int{"b": 2}}
	if err := store.UpsertDay(ctx, "2026-01-14", second); err != nil {
		t.Fatalf("second UpsertDay: %v", err)
	}

	if got := countTableRows(t, db, "stat_day"); got != 1 {
		t.Fatalf("stat_day rows = %d, want 1", got)
	}
	var row statDayRow
	if err := db.Table("stat_day").Where("bucket_date = ?", "2026-01-14").Scan(&row).Error; err != nil {
		t.Fatalf("scan stat_day: %v", err)
	}
	if row.PVCount != 2 || row.BounceSessionCount != 0 {
		t.Fatalf("stat_day = %+v, want pv=2 bounce=0 (second run wins)", row)
	}
	if row.EventCounts != `{"b":2}` {
		t.Fatalf("EventCounts = %q, want {\"b\":2}", row.EventCounts)
	}
}

// TestGormStoreTransactionRollback pins the transactional boundary: when the
// INSERT fails (simulated by a BEFORE INSERT trigger raising ABORT when
// pv_count = 2), the DELETE in the same transaction must roll back, leaving the
// original row untouched — the v11 "先删后插同一事务" guarantee.
func TestGormStoreTransactionRollback(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	store := NewGormStore(db)
	m1 := Metrics{PVCount: 1, UVCount: 1, SessionCount: 1, BounceSessionCount: 1, EventCounts: map[string]int{}}
	if err := store.UpsertDay(ctx, "2026-01-14", m1); err != nil {
		t.Fatalf("seed UpsertDay: %v", err)
	}

	var before struct {
		ID         int64
		PVCount    int
		ComputedAt string
	}
	if err := db.Table("stat_day").Select("id", "pv_count", "computed_at").
		Where("bucket_date = ?", "2026-01-14").Scan(&before).Error; err != nil {
		t.Fatalf("read before: %v", err)
	}

	if err := db.Exec(`
		CREATE TRIGGER force_insert_fail BEFORE INSERT ON stat_day
		FOR EACH ROW WHEN NEW.pv_count = 2
		BEGIN
			SELECT RAISE(ABORT, 'forced insert failure');
		END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	m2 := Metrics{PVCount: 2, UVCount: 2, SessionCount: 2, BounceSessionCount: 2, EventCounts: map[string]int{}}
	if err := store.UpsertDay(ctx, "2026-01-14", m2); err == nil {
		t.Fatal("UpsertDay with forced insert failure err = nil, want non-nil")
	}

	var after struct {
		ID         int64
		PVCount    int
		ComputedAt string
	}
	if err := db.Table("stat_day").Select("id", "pv_count", "computed_at").
		Where("bucket_date = ?", "2026-01-14").Scan(&after).Error; err != nil {
		t.Fatalf("read after: %v", err)
	}
	if after.ID != before.ID || after.ComputedAt != before.ComputedAt {
		t.Fatalf("row replaced on rollback: before=(%d,%q) after=(%d,%q)", before.ID, before.ComputedAt, after.ID, after.ComputedAt)
	}
	if after.PVCount != 1 {
		t.Fatalf("pv_count after rollback = %d, want 1 (old row preserved)", after.PVCount)
	}
}

// TestGormRollupDayEndToEnd runs the whole Service over the GORM adapter with a
// frozen clock, asserting the default "yesterday" bucket and the persisted row.
func TestGormRollupDayEndToEnd(t *testing.T) {
	db := newTestDB(t)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

	insertSession(t, db, "s1", "v1", "2026-01-14 09:00:00")
	insertSession(t, db, "s2", "v1", "2026-01-14 10:00:00")
	insertPV(t, db, "s1", "2026-01-14 09:30:00")
	insertPV(t, db, "s1", "2026-01-14 10:30:00")
	insertPV(t, db, "s2", "2026-01-14 10:30:00")
	insertEvent(t, db, "s1", "ad_click", "2026-01-14 09:30:00")

	svc := New(NewGormStore(db), WithClock(func() time.Time { return now }))
	res, err := svc.RollupDay(context.Background(), "")
	if err != nil {
		t.Fatalf("RollupDay: %v", err)
	}
	if res.BucketDate != "2026-01-14" {
		t.Fatalf("BucketDate = %q, want 2026-01-14", res.BucketDate)
	}
	if res.PVCount != 3 || res.SessionCount != 2 || res.UVCount != 1 || res.BounceSessionCount != 1 || res.EventCount != 1 {
		t.Fatalf("Result = %+v, want pv=3 session=2 uv=1 bounce=1 events=1", res)
	}
	if got := countTableRows(t, db, "stat_day"); got != 1 {
		t.Fatalf("stat_day rows = %d, want 1", got)
	}
	var row statDayRow
	if err := db.Table("stat_day").Where("bucket_date = ?", "2026-01-14").Scan(&row).Error; err != nil {
		t.Fatalf("scan stat_day: %v", err)
	}
	if row.PVCount != 3 || row.UVCount != 1 || row.SessionCount != 2 || row.BounceSessionCount != 1 {
		t.Fatalf("stat_day = %+v, want pv=3 uv=1 session=2 bounce=1", row)
	}
}

// TestGormStoreNilDBFailsClosed pins that a GormStore over a nil db fails closed
// (ErrStoreNotWired) rather than panicking.
func TestGormStoreNilDBFailsClosed(t *testing.T) {
	store := NewGormStore(nil)
	if _, err := store.ComputeMetrics(context.Background(), "2026-01-14 00:00:00", "2026-01-15 00:00:00"); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("ComputeMetrics(nil db) err = %v, want ErrStoreNotWired", err)
	}
	if err := store.UpsertDay(context.Background(), "2026-01-14", Metrics{}); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("UpsertDay(nil db) err = %v, want ErrStoreNotWired", err)
	}
}
