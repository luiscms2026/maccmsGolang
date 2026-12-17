// Package d15 is the S31509 cross-package contract regression for the D15
// 「统计、监控、审计与告警」ops domain. It is NOT a re-run of the per-slice
// TestD15 unit tests (those already cover each slice over MemoryStore/SQLite
// doubles). This package composes the already-delivered slices over their
// REAL production seams — real gin HTTP, real MySQL (GORM adapters) and real
// Valkey (go-redis) — to close the cross-package gaps the slices cannot see in
// isolation:
//
//   - G03 (cases.tsv TestD15/G03, 15-ops.md:105) 留存跨包 DELETE+INSERT 幂等:
//     retention.Service.ComputeBatch drives the real retention.GormStore over
//     real MySQL stat_session/stat_retention; replaying the same reference day
//     converges to exactly one row under uk_cohort_type_interval.
//   - G05 (cases.tsv TestD15/G05, 15-ops.md:107) Valkey 故障不放大: metrics.
//     MetricsService, alert.AlertEvaluateService and ipblock.IpBlockService are
//     composed over a single Valkey dependency. When Valkey is down,
//     SumRecentMinutes surfaces ErrMetricsUnavailable, alert evaluation skips
//     the round (Skipped, exit-0 semantics) instead of "reading zero", and
//     ipblock.IsBlocked fails open — never a 5xx, never a DB fallback.
//   - G06 (cases.tsv TestD15/G06, 15-ops.md:108) 管理审计写入可观测: a real gin
//     write endpoint records through audit.Recorder into real MySQL admin_audit
//     (GORM store) and the real api/v1/ops/audit HTTP adapter serves
//     GET /admin/audits, proving action, success<400, IP truncation and
//     sensitive-parameter masking end to end.
//
// Fault injection: "Valkey down" is a genuine over-the-wire connection failure
// (a go-redis client pointed at an address nothing listens on), the same
// fail-closed/fail-open negative the service slices already pin; the positive
// halves run against a real synthetic Valkey.
//
// Gating follows the established env-gated integration convention (ledger /
// h04 / cmsusers): MYSQL_DSN (server-level, no database name) and VALKEY_ADDR
// unset → skip (the no-infra unit run); set but unreachable → fail (a
// mis-configured run must never masquerade as a pass). Each run provisions a
// dedicated throwaway MySQL database and a dedicated Valkey logical DB, both
// reclaimed on cleanup. All data is synthetic; no real credentials, keys or
// business data are read or written.
package d15

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Environment gates. MYSQL_DSN must be a server-level go-sql-driver DSN with
// no database name (ending in '/', e.g. root:pw@tcp(mysql:3306)/), from which
// this package creates a dedicated throwaway database — the same convention as
// integration/ledger. VALKEY_ADDR must point at a standalone synthetic Valkey
// instance (the same convention as integration/cmsusers). Each is isolated to
// a dedicated logical DB / DB number so the run is self-contained.
const (
	envMySQLDSN    = "MYSQL_DSN"
	envValkeyAddr  = "VALKEY_ADDR"
	valkeyTestDB   = 13
	dbNamePrefix   = "mgo_d15_"
	valkeyFlushMsg = "VALKEY_ADDR not set; needs a standalone synthetic Valkey instance"
)

// mysqlFixture holds the dedicated throwaway database plus its *gorm.DB.
type mysqlFixture struct {
	db   *gorm.DB
	name string
}

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by
// MYSQL_DSN, provisions a dedicated throwaway database, and runs schemaDDL in
// it. Unset DSN → skip; set but unreachable → fail. The datetimes this package
// touches are fixed-width "Y-m-d H:i:s" VARCHAR strings (v11 semantics), so the
// raw []byte the driver returns scans cleanly into the string columns the
// adapters declare.
func openMySQL(t *testing.T) *mysqlFixture {
	t.Helper()
	dsn := os.Getenv(envMySQLDSN)
	if dsn == "" {
		t.Skip("MYSQL_DSN not set; needs a standalone synthetic MySQL 8.4 instance for cross-package ops regression")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse %s: %v", envMySQLDSN, err)
	}
	if cfg.DBName != "" {
		t.Fatalf("MYSQL_DSN must be a server-level DSN without a database name (ending in '/'), got %q", cfg.DBName)
	}

	// Server-level connection only to create/drop the dedicated database.
	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("%s%d", dbNamePrefix, time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	// Dedicated-database connection.
	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"

	db, err := gorm.Open(gormmysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(16)
	sqlDB.SetMaxIdleConns(4)
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}

	f := &mysqlFixture{db: db, name: name}
	t.Cleanup(func() {
		if err := db.Exec("DROP DATABASE IF EXISTS `" + name + "`").Error; err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
		_ = sqlDB.Close()
	})

	resetSchema(t, db)
	return f
}

// openValkey connects to the isolated synthetic Valkey instance on a dedicated
// logical DB and flushes it, so the run is self-isolated. Unset addr → skip;
// set but unreachable → fail.
func openValkey(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv(envValkeyAddr)
	if addr == "" {
		t.Skip(valkeyFlushMsg)
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: valkeyTestDB})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := t.Context()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("valkey flushdb: %v", err)
	}
	return rdb
}

// deadValkey is the fault-injection client: a genuine go-redis client pointed
// at an address nothing listens on, so every command fails over the wire the
// same way a stopped Valkey does. MaxRetries<0 disables retries so the failure
// is immediate and deterministic.
func deadValkey(t *testing.T) *redis.Client {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		DialTimeout:  300 * time.Millisecond,
		ReadTimeout:  300 * time.Millisecond,
		WriteTimeout: 300 * time.Millisecond,
		MaxRetries:   -1,
	})
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

// schemaDDL is the synthetic MySQL 8.4 schema this package drives, mirroring
// the v11 column shapes the slices' GORM adapters read/write (alert_rule /
// alert_event, ip_block, stat_session / stat_retention, admin_audit). Datetime
// columns are VARCHAR(19): every adapter in this domain treats datetimes as the
// fixed-width "Y-m-d H:i:s" string (v11 date() output), so a plain string
// column is semantically identical for these queries and keeps the round-trip
// unambiguous. `last_value` is backtick-quoted because it is a MySQL 8.x window
// function name.
var schemaDDL = []string{
	`CREATE TABLE alert_rule (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		name VARCHAR(100) NOT NULL,
		enabled INT NOT NULL DEFAULT 1,
		source VARCHAR(20) NOT NULL DEFAULT 'metric',
		metric VARCHAR(191) NOT NULL,
		tag VARCHAR(191) NOT NULL DEFAULT '',
		aggregate VARCHAR(20) NOT NULL DEFAULT 'count',
		window_minutes INT NOT NULL DEFAULT 5,
		comparator VARCHAR(20) NOT NULL DEFAULT 'gt',
		threshold DOUBLE NOT NULL DEFAULT 0,
		for_minutes INT NOT NULL DEFAULT 3,
		severity INT NOT NULL DEFAULT 2,
		silence_minutes INT NOT NULL DEFAULT 30,
		recover_minutes INT NOT NULL DEFAULT 3,
		channels VARCHAR(255) NOT NULL DEFAULT '',
		channel_target VARCHAR(255) NOT NULL DEFAULT '',
		detect_mode VARCHAR(20) NOT NULL DEFAULT 'threshold',
		detect_param TEXT,
		pending_since BIGINT NOT NULL DEFAULT 0,
		pending_last_hit BIGINT NOT NULL DEFAULT 0,
		recover_since BIGINT NOT NULL DEFAULT 0,
		` + "`last_value`" + ` DOUBLE NULL,
		last_evaluated_at VARCHAR(19) NULL,
		created_at VARCHAR(19) NOT NULL,
		updated_at VARCHAR(19) NOT NULL,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,

	`CREATE TABLE alert_event (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		alert_rule_id BIGINT UNSIGNED NOT NULL,
		rule_name VARCHAR(100) NOT NULL DEFAULT '',
		metric VARCHAR(191) NOT NULL DEFAULT '',
		severity INT NOT NULL DEFAULT 2,
		status VARCHAR(20) NOT NULL DEFAULT 'triggered',
		value DOUBLE NOT NULL DEFAULT 0,
		baseline DOUBLE NOT NULL DEFAULT 0,
		threshold DOUBLE NOT NULL DEFAULT 0,
		summary TEXT,
		start_ts BIGINT NOT NULL DEFAULT 0,
		last_ts BIGINT NOT NULL DEFAULT 0,
		end_ts BIGINT NOT NULL DEFAULT 0,
		notify_ts BIGINT NOT NULL DEFAULT 0,
		notify_cnt BIGINT NOT NULL DEFAULT 0,
		notify_result TEXT,
		created_at VARCHAR(19) NOT NULL DEFAULT '',
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,

	`CREATE TABLE ip_block (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		ip_or_cidr VARCHAR(64) NOT NULL,
		reason VARCHAR(255) NOT NULL DEFAULT '',
		source VARCHAR(20) NOT NULL,
		created_by VARCHAR(60) NOT NULL DEFAULT 'system',
		expires_at VARCHAR(19) NOT NULL,
		revoked_at VARCHAR(19) NULL,
		revoked_by VARCHAR(60) NULL,
		created_at VARCHAR(19) NOT NULL,
		PRIMARY KEY (id),
		KEY idx_ip_or_cidr (ip_or_cidr),
		KEY idx_expires_at (expires_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,

	`CREATE TABLE stat_session (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		session_id VARCHAR(32) NOT NULL,
		first_source VARCHAR(255) NULL,
		device_category VARCHAR(20) NULL,
		ip_truncated VARCHAR(45) NULL,
		started_at VARCHAR(19) NULL,
		ended_at VARCHAR(19) NULL,
		PRIMARY KEY (id),
		UNIQUE KEY uk_session_id (session_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,

	`CREATE TABLE stat_retention (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		cohort_date VARCHAR(10) NOT NULL,
		cohort_type VARCHAR(20) NOT NULL DEFAULT 'visitor',
		interval_days INT NOT NULL,
		cohort_size INT NOT NULL DEFAULT 0,
		returned_count INT NOT NULL DEFAULT 0,
		computed_at VARCHAR(19) NOT NULL,
		created_at VARCHAR(19) NOT NULL,
		updated_at VARCHAR(19) NOT NULL,
		PRIMARY KEY (id),
		UNIQUE KEY uk_cohort_type_interval (cohort_date, cohort_type, interval_days)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,

	`CREATE TABLE admin_audit (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		admin_id INT UNSIGNED NOT NULL DEFAULT 0,
		admin_username VARCHAR(60) NOT NULL DEFAULT '',
		action VARCHAR(100) NOT NULL DEFAULT '',
		target_mid INT NULL DEFAULT NULL,
		target_rid INT NULL DEFAULT NULL,
		target_resource VARCHAR(60) NULL DEFAULT NULL,
		target_id INT NULL DEFAULT NULL,
		request_summary JSON NULL DEFAULT NULL,
		success TINYINT UNSIGNED NOT NULL DEFAULT 1,
		error_code VARCHAR(60) NULL DEFAULT NULL,
		ip_truncated VARCHAR(45) NOT NULL DEFAULT '',
		ua_category VARCHAR(20) NOT NULL DEFAULT 'unknown',
		created_at VARCHAR(19) NOT NULL,
		PRIMARY KEY (id),
		KEY idx_created_at (created_at),
		KEY idx_admin_id (admin_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,
}

// dropTables lists every table schemaDDL creates, in reverse dependency order,
// for the reentrant reset.
var dropTables = []string{
	"alert_event",
	"alert_rule",
	"ip_block",
	"stat_retention",
	"stat_session",
	"admin_audit",
}

// resetSchema drops and recreates every table so each scenario starts from a
// genuinely empty database (reentrant, never touches real data).
func resetSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, name := range dropTables {
		if err := db.Exec("DROP TABLE IF EXISTS " + name).Error; err != nil {
			t.Fatalf("drop %s: %v", name, err)
		}
	}
	for _, stmt := range schemaDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
}

// TestD15 is the domain-15 entry for this cross-package regression, so
// `go test ./... -run '^TestD15$'` runs the real cases (the same convention as
// the per-slice TestD15 entries and the contract1001/contract1002 packages).
func TestD15(t *testing.T) {
	t.Run("G03_retention_replay_idempotent", testG03RetentionReplayIdempotent)
	t.Run("G05_valkey_fault", func(t *testing.T) {
		t.Run("up_blocks_and_sums", testG05ValkeyUpBlocksAndSums)
		t.Run("down_skips_and_fails_open", testG05ValkeyDownSkipsAndFailsOpen)
	})
	t.Run("G06_admin_audit_recorded", func(t *testing.T) {
		t.Run("write_success_recorded_masked", testG06WriteSuccessRecordedMasked)
		t.Run("write_failure_error_code", testG06WriteFailureErrorCode)
	})
}
