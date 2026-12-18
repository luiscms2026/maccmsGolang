package seckilladmin

// MySQL regression tests for the GORM adapter. They pin the r23-343 /
// r23-348 S71800 P1: under the production DSN (parseTime=True&loc=Local,
// server/model/system/request/sys_init.go:69) the go-sql-driver scans a
// DATETIME column into a string field as RFC3339/RFC3339Nano text, so
// seckill.created_at came back as "2026-12-19T03:38:37+08:00" instead of the
// v11 "2026-12-19 03:38:37" literal — and Create/Detail/List/Update returned
// inconsistent shapes. The fix is the read-side normalizeCreatedAt in
// admin_gorm.go; these tests run against a real isolated MySQL 8.4 with
// parseTime=True and a fixed +08:00 loc to reproduce that exact shape.
//
// They are gated on the MYSQL_DSN environment variable (a server-level DSN
// without a database name, e.g. root:pw@tcp(mysql:3306)/). Without it they
// skip so the unit run stays green; with it set they fail — not skip — when
// the instance is unreachable, per the anti-empty-run convention. Only
// synthetic, throwaway data is created and the dedicated database is dropped
// on cleanup.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	gomysql "github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// adminMySQLSchemaDDL is the synthetic MySQL schema for the seckill /
// seckill_user tables this test touches, mirroring v11 migration
// 20260910000009_create_points_trade_tables.php:172 (with the later seq column
// from 20260918000301 for the three-column seckill_user unique key).
var adminMySQLSchemaDDL = []string{
	`CREATE TABLE seckill (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
		name VARCHAR(100) NOT NULL DEFAULT '',
		target_type VARCHAR(20) NOT NULL DEFAULT 'vip_group',
		target_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
		target_long VARCHAR(10) NOT NULL DEFAULT 'month',
		origin_points BIGINT UNSIGNED NOT NULL DEFAULT 0,
		price_points BIGINT UNSIGNED NOT NULL DEFAULT 0,
		total BIGINT UNSIGNED NOT NULL DEFAULT 0,
		sold BIGINT UNSIGNED NOT NULL DEFAULT 0,
		per_user INT UNSIGNED NOT NULL DEFAULT 1,
		start_at DATETIME NULL,
		end_at DATETIME NULL,
		status TINYINT UNSIGNED NOT NULL DEFAULT 1,
		created_at DATETIME NULL,
		KEY idx_status_time (status, start_at, end_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE seckill_user (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
		seckill_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
		user_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
		seq INT UNSIGNED NOT NULL DEFAULT 1,
		order_code VARCHAR(30) NOT NULL DEFAULT '',
		created_at DATETIME NULL,
		UNIQUE KEY uk_seckill_user (seckill_id, user_id, seq)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

// mysqlSkipMsg is recorded when the isolated synthetic MySQL instance is not
// configured; the gate keeps the unit run green without a MySQL while the
// container run (MYSQL_DSN set) executes every assertion for real.
const mysqlSkipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for parseTime=true regression"

// openAdminMySQL connects to the isolated synthetic MySQL instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name),
// creates a dedicated throwaway database, applies the synthetic schema, and
// returns a *gorm.DB dialed with parseTime=True and a fixed +08:00 loc so the
// RFC3339 read-back shape is deterministic regardless of the host timezone. The
// test is skipped when MYSQL_DSN is unset but fails when it is set and
// unreachable.
func openAdminMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip(mysqlSkipMsg)
	}
	cfg, err := gomysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MYSQL_DSN: %v", err)
	}
	if cfg.DBName != "" {
		t.Fatalf("MYSQL_DSN must be a server-level DSN without a database name (ending in '/'), got %q", cfg.DBName)
	}

	// Server-level connection to create the dedicated database.
	admin, err := gorm.Open(gormmysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("mgo_seckilladmin_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	// Dedicated-database connection, parseTime=True with a fixed +08:00 loc.
	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.FixedZone("Asia/Shanghai", 8*3600)
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"

	// Pass the *mysql.Config directly (not cfg.FormatDSN()) so the fixed
	// *time.Location survives — FormatDSN would serialize it as
	// `loc=Asia/Shanghai`, which ParseDSN resolves via time.LoadLocation and
	// thus fails in containers without tzdata.
	db, err := gorm.Open(gormmysql.New(gormmysql.Config{DSNConfig: cfg}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
	}
	for _, ddl := range adminMySQLSchemaDDL {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("apply schema: %v", err)
		}
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP DATABASE IF EXISTS `" + name + "`").Error; err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	return db
}

// TestGormStoreCreatedAtNormalizedOverMySQL pins the S71800 P1 regression over
// real MySQL with parseTime=True: a created_at DATETIME that the driver scans
// back as RFC3339 text (carrying the +08:00 loc) must be normalized to the v11
// "Y-m-d H:i:s" literal on every read path, so Create/Detail/List/Update all
// return the identical shape.
func TestGormStoreCreatedAtNormalizedOverMySQL(t *testing.T) {
	db := openAdminMySQL(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))
	svc.now = func() time.Time { return testNow }

	created, err := svc.Create(ctx, validInput())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	want := testNow.Format(datetimeLayout)
	if created.CreatedAt != want {
		t.Fatalf("Create().CreatedAt = %q, want %q", created.CreatedAt, want)
	}

	detail, err := svc.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if detail.CreatedAt != want {
		t.Fatalf("Detail().CreatedAt = %q, want %q (RFC3339 not normalized)", detail.CreatedAt, want)
	}

	items, total, err := svc.List(ctx, ListFilter{}, 1, 20)
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("List() = total %d items %d err %v, want 1 row", total, len(items), err)
	}
	if items[0].CreatedAt != want {
		t.Fatalf("List().CreatedAt = %q, want %q (RFC3339 not normalized)", items[0].CreatedAt, want)
	}

	in := validInput()
	in.Name = "改名"
	updated, err := svc.Update(ctx, created.ID, in)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.CreatedAt != want {
		t.Fatalf("Update().CreatedAt = %q, want %q (RFC3339 not normalized)", updated.CreatedAt, want)
	}
}

// TestGormStoreListActiveOverMySQL pins the running-seckill list over real
// MySQL: the status=1 + window filter, id-desc order and per-user
// purchased_count/limit_reached all hold when the rows are read back through
// parseTime=True (which also exercises the created_at normalization on the
// ListActive read path).
func TestGormStoreListActiveOverMySQL(t *testing.T) {
	db := openAdminMySQL(t)
	ctx := context.Background()
	svc := NewService(NewGormStore(db))
	svc.now = func() time.Time { return testNow }

	active := mustCreate(t, svc, ctx, withWindow("2026-12-17 00:00:00", "2026-12-17 23:59:59"))
	future := mustCreate(t, svc, ctx, withWindow("2026-12-18 00:00:00", "2026-12-19 00:00:00"))
	if _, err := svc.SetStatus(ctx, []int64{future.ID}, StatusDisabled); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if err := db.Exec("INSERT INTO seckill_user (seckill_id, user_id, seq, order_code, created_at) VALUES (?, ?, 1, 'S', ?)",
		active.ID, 10, testNow.Format(datetimeLayout)).Error; err != nil {
		t.Fatalf("seed purchase: %v", err)
	}

	page, err := svc.ListActive(ctx, 10, 1, 100)
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != active.ID {
		t.Fatalf("ListActive() = total %d items %+v, want only active id %d", page.Total, page.Items, active.ID)
	}
	if page.Items[0].PurchasedCount != 1 || !page.Items[0].LimitReached {
		t.Fatalf("active item = purchased %d reached %v, want 1 true", page.Items[0].PurchasedCount, page.Items[0].LimitReached)
	}
	if page.Items[0].CreatedAt != testNow.Format(datetimeLayout) {
		t.Fatalf("ListActive().CreatedAt = %q, want %q (RFC3339 not normalized)", page.Items[0].CreatedAt, testNow.Format(datetimeLayout))
	}
}
