package dashboardrefresh

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 columns the dashboard:refresh command reads. bucket_date
// is stored as TEXT "Y-m-d" and created_at as TEXT "Y-m-d H:i:s" (the SQLite
// analogue of the MySQL DATE / DATETIME columns under parseTime=false).
var schemaDDL = []string{
	`CREATE TABLE vod (id INTEGER PRIMARY KEY, recycled_at TEXT, created_at TEXT)`,
	`CREATE TABLE art (id INTEGER PRIMARY KEY, recycled_at TEXT, created_at TEXT)`,
	`CREATE TABLE manga (id INTEGER PRIMARY KEY, recycled_at TEXT, created_at TEXT)`,
	`CREATE TABLE actor (id INTEGER PRIMARY KEY, recycled_at TEXT, created_at TEXT)`,
	`CREATE TABLE topic (id INTEGER PRIMARY KEY, recycled_at TEXT, created_at TEXT)`,
	`CREATE TABLE user (id INTEGER PRIMARY KEY, status INTEGER, created_at TEXT)`,
	`CREATE TABLE collect_run (id INTEGER PRIMARY KEY, status INTEGER)`,
	`CREATE TABLE payment_order (id INTEGER PRIMARY KEY, status INTEGER, price REAL, created_at TEXT)`,
	`CREATE TABLE metric_day (id INTEGER PRIMARY KEY, metric TEXT, bucket_date TEXT, event_count INTEGER, max_value REAL)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "dashboard-refresh.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func TestGormStoreContentCounts(t *testing.T) {
	db := openTestDB(t)
	for _, ins := range []string{
		"INSERT INTO vod (recycled_at, created_at) VALUES (NULL, '2026-01-20 10:00:00')",
		"INSERT INTO vod (recycled_at, created_at) VALUES ('2026-01-19 10:00:00', '2026-01-19 10:00:00')",
		"INSERT INTO vod (recycled_at, created_at) VALUES (NULL, '2026-01-20 11:00:00')",
	} {
		if err := db.Exec(ins).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	s := NewGormStore(db)

	n, err := s.ContentCount(context.Background(), "vod")
	if err != nil {
		t.Fatalf("ContentCount: %v", err)
	}
	if n != 2 {
		t.Fatalf("vod non-recycled count = %d, want 2", n)
	}
	if _, err := s.ContentCount(context.Background(), "evil; DROP TABLE vod"); err == nil {
		t.Fatal("unknown content table must be rejected")
	}
}

func TestGormStoreMemberAndCollect(t *testing.T) {
	db := openTestDB(t)
	for _, ins := range []string{
		"INSERT INTO user (status, created_at) VALUES (1, '2026-01-20 10:00:00')",
		"INSERT INTO user (status, created_at) VALUES (0, '2026-01-19 10:00:00')",
		"INSERT INTO user (status, created_at) VALUES (1, '2026-01-18 10:00:00')",
		"INSERT INTO collect_run (status) VALUES (1)",
		"INSERT INTO collect_run (status) VALUES (2)",
	} {
		if err := db.Exec(ins).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	s := NewGormStore(db)

	total, _ := s.MemberTotal(context.Background())
	if total != 3 {
		t.Fatalf("MemberTotal = %d, want 3", total)
	}
	active, _ := s.MemberActive(context.Background())
	if active != 2 {
		t.Fatalf("MemberActive = %d, want 2", active)
	}
	newToday, _ := s.MemberNewToday(context.Background(), "2026-01-20 00:00:00")
	if newToday != 1 {
		t.Fatalf("MemberNewToday = %d, want 1", newToday)
	}
	running, _ := s.CollectRunning(context.Background())
	if running != 1 {
		t.Fatalf("CollectRunning = %d, want 1", running)
	}
}

func TestGormStoreGroupedByDay(t *testing.T) {
	db := openTestDB(t)
	for _, ins := range []string{
		"INSERT INTO user (status, created_at) VALUES (1, '2026-01-19 10:00:00')",
		"INSERT INTO user (status, created_at) VALUES (1, '2026-01-19 11:00:00')",
		"INSERT INTO user (status, created_at) VALUES (1, '2026-01-20 10:00:00')",
		"INSERT INTO payment_order (status, price, created_at) VALUES (1, 10.50, '2026-01-19 10:00:00')",
		"INSERT INTO payment_order (status, price, created_at) VALUES (1, 5.25, '2026-01-19 11:00:00')",
		"INSERT INTO payment_order (status, price, created_at) VALUES (2, 999, '2026-01-20 10:00:00')",
		"INSERT INTO vod (recycled_at, created_at) VALUES (NULL, '2026-01-20 10:00:00')",
		"INSERT INTO vod (recycled_at, created_at) VALUES (NULL, '2026-01-20 11:00:00')",
		"INSERT INTO vod (recycled_at, created_at) VALUES ('2026-01-20 12:00:00', '2026-01-20 12:00:00')",
	} {
		if err := db.Exec(ins).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	s := NewGormStore(db)
	start := "2026-01-19 00:00:00"
	end := "2026-01-21 00:00:00"

	reg, err := s.RegistrationsByDay(context.Background(), start, end)
	if err != nil {
		t.Fatalf("RegistrationsByDay: %v", err)
	}
	if reg["2026-01-19"] != 2 || reg["2026-01-20"] != 1 {
		t.Fatalf("registrations = %v", reg)
	}

	pay, err := s.PaymentsByDay(context.Background(), start, end)
	if err != nil {
		t.Fatalf("PaymentsByDay: %v", err)
	}
	// 10.50 + 5.25 = 15.75 on 01-19; the status=2 row on 01-20 is excluded.
	if pay["2026-01-19"] != 15.75 {
		t.Fatalf("payments 01-19 = %v, want 15.75", pay["2026-01-19"])
	}
	if _, ok := pay["2026-01-20"]; ok {
		t.Fatalf("payments must exclude status=2: %v", pay)
	}

	added, err := s.ContentAddedByDay(context.Background(), "vod", start, end)
	if err != nil {
		t.Fatalf("ContentAddedByDay: %v", err)
	}
	// 2 non-recycled on 01-20 (the recycled row is excluded).
	if added["2026-01-20"] != 2 {
		t.Fatalf("content added 01-20 = %v, want 2", added["2026-01-20"])
	}
}

func TestGormStoreMetricDay(t *testing.T) {
	db := openTestDB(t)
	for _, ins := range []string{
		"INSERT INTO metric_day (metric, bucket_date, event_count, max_value) VALUES ('http_request', '2026-01-19', 100, NULL)",
		"INSERT INTO metric_day (metric, bucket_date, event_count, max_value) VALUES ('http_request', '2026-01-20', 200, NULL)",
		"INSERT INTO metric_day (metric, bucket_date, event_count, max_value) VALUES ('http_error', '2026-01-20', 3, NULL)",
		"INSERT INTO metric_day (metric, bucket_date, event_count, max_value) VALUES ('host_cpu_percent', '2026-01-20', 5, 42.5)",
		"INSERT INTO metric_day (metric, bucket_date, event_count, max_value) VALUES ('host_cpu_percent', '2026-01-21', 5, 99.9)",
	} {
		if err := db.Exec(ins).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	s := NewGormStore(db)

	series, err := s.MetricSeriesByDay(context.Background(), []string{"http_request", "http_error"}, "2026-01-19", "2026-01-20")
	if err != nil {
		t.Fatalf("MetricSeriesByDay: %v", err)
	}
	if series["http_request"]["2026-01-19"] != 100 || series["http_request"]["2026-01-20"] != 200 {
		t.Fatalf("series = %v", series)
	}
	if series["http_error"]["2026-01-20"] != 3 {
		t.Fatalf("series = %v", series)
	}

	maxima, err := s.MetricMaximaByDay(context.Background(), []string{"host_cpu_percent"}, "2026-01-19", "2026-01-20")
	if err != nil {
		t.Fatalf("MetricMaximaByDay: %v", err)
	}
	if maxima["host_cpu_percent"]["2026-01-20"] != 42.5 {
		t.Fatalf("maxima = %v", maxima)
	}
	// 2026-01-21 is outside the window, so it must not appear.
	if _, ok := maxima["host_cpu_percent"]["2026-01-21"]; ok {
		t.Fatalf("maxima must exclude out-of-window day: %v", maxima)
	}
}
