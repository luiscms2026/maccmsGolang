// Package bootstrap is the F00 integration slice for the controlled
// first-super-admin initialization boundary (docs/issues.md F00,
// docs/reference/domains/01-admin.md H.3, plans/20261215-go-rewrite.md M0).
//
// It exercises the real service/cmsadmin/bootstrap Service against a real,
// isolated MySQL 8.4 instance. The SQLite unit tests in
// service/cmsadmin/bootstrap cannot observe three things that only real MySQL
// provides:
//
//   - MySQL's FOR UPDATE row/gap locking (SQLite strips FOR UPDATE), which is
//     the concurrency barrier that keeps racing first-boot initializations from
//     minting two super-admins;
//   - the unique-constraint backstop on sys_users.username (v11 admin.name UK,
//     utf8mb4_0900_ai_ci), the second line of defence;
//   - a genuine MySQL server restart, which must NOT cause the already-created
//     first super-admin to be recreated.
//
// Precondition (独立MySQL, F00/T09): a dedicated MySQL 8.4 with
// restart=always and a persistent named volume, reachable only over an
// internal network with no host ports. Connection config is injected via the
// DB_* environment variables. When any of them is missing the test FAILS
// (never skips and never passes), so an unprovisioned environment cannot
// masquerade as a green run.
//
// Closed loop verified here:
//
//  1. 首管初始化 — first Initialize on an empty database mints exactly one
//     enabled super-admin (authority_id=888, enable=1) plus one system
//     admin:create audit row;
//  2. 并发冲突 — many racing initializations, wrapped in v11 DeadlockRetry
//     semantics (retry only InnoDB deadlock 1213, bounded, small backoff),
//     converge to at most one super-admin and one audit row;
//  3. 数据库重启不重建首管 — a genuine restart preserves the first
//     super-admin, and re-initialization is idempotent (no second account, no
//     extra audit row), even when the retried call uses a different username.
//
// Run example (from the server module, inside a golang:1.26.12 container on
// the same internal network as the MySQL service, GOPROXY=off):
//
//	go test -count=1 -v ./integration/bootstrap/ -run '^TestF00$'
package bootstrap

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	cmsbootstrap "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/bootstrap"
	"github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// dbConfig carries the isolated MySQL connection settings, injected via
// environment only. Nothing here is a real secret: the closeout harness
// generates synthetic, ephemeral credentials per run.
type dbConfig struct {
	host     string
	port     string
	user     string
	password string
	name     string
	rootUser string
	rootPass string
}

// mustDBConfig reads the DB_* environment variables and fails the test when
// the independent-MySQL precondition is not provisioned. Failing (rather than
// skipping) is deliberate: a missing stack must never look like a pass.
func mustDBConfig(t *testing.T) dbConfig {
	t.Helper()
	cfg := dbConfig{
		host:     os.Getenv("DB_HOST"),
		port:     envOr("DB_PORT", "3306"),
		user:     os.Getenv("DB_USER"),
		password: os.Getenv("DB_PASSWORD"),
		name:     os.Getenv("DB_NAME"),
		rootUser: envOr("DB_ROOT_USER", "root"),
		rootPass: os.Getenv("DB_ROOT_PASSWORD"),
	}
	missing := []string{}
	if cfg.host == "" {
		missing = append(missing, "DB_HOST")
	}
	if cfg.user == "" {
		missing = append(missing, "DB_USER")
	}
	if cfg.password == "" {
		missing = append(missing, "DB_PASSWORD")
	}
	if cfg.name == "" {
		missing = append(missing, "DB_NAME")
	}
	if cfg.rootPass == "" {
		missing = append(missing, "DB_ROOT_PASSWORD")
	}
	if len(missing) > 0 {
		t.Fatalf("independent MySQL precondition not met: missing %v (provision an isolated mysql:8.4 with restart=always + persistent volume and set these env vars)", missing)
	}
	return cfg
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// dsn builds the go-sql-driver DSN for the app account. parseTime is required
// for loc=UTC; the synthetic credentials never leave the internal network.
func (c dbConfig) dsn() string {
	return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&charset=utf8mb4&loc=UTC&timeout=5s&readTimeout=10s&writeTimeout=10s",
		c.user, c.password, c.host, c.port, c.name)
}

func (c dbConfig) rootDSN() string {
	return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&charset=utf8mb4&loc=UTC&timeout=5s&readTimeout=10s&writeTimeout=10s",
		c.rootUser, c.rootPass, c.host, c.port, c.name)
}

// openAppDB opens a gorm handle with TranslateError so the unique-constraint
// backstop surfaces as gorm.ErrDuplicatedKey (as the production dialector is
// documented to do), and a write-capable pool sized for the concurrency test.
func openAppDB(t *testing.T, cfg dbConfig) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gormmysql.Open(cfg.dsn()), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open mysql gorm: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(16)
	sqlDB.SetMaxIdleConns(4)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return db
}

// openAppSQL opens a plain database/sql handle for the app account, used for
// the restart probes (fresh connections after a genuine shutdown).
func openAppSQL(cfg dbConfig) (*sql.DB, error) {
	return sql.Open("mysql", cfg.dsn())
}

// openRootSQL opens a root handle used solely to issue SHUTDOWN on the
// isolated stack. It is never used to read or write application data.
func openRootSQL(cfg dbConfig) (*sql.DB, error) {
	return sql.Open("mysql", cfg.rootDSN())
}

// schemaStatements is the minimal, v11-faithful schema the bootstrap Service
// touches. sys_users mirrors the GVA stock columns the service writes plus the
// v11 admin.name UK (utf8mb4_0900_ai_ci) that is the production backstop;
// admin_audit mirrors v11 20260921000101_create_admin_audit_table.php.
var schemaStatements = []string{
	`CREATE TABLE sys_users (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		created_at DATETIME(3) NULL,
		updated_at DATETIME(3) NULL,
		deleted_at DATETIME(3) NULL,
		username VARCHAR(64) NOT NULL,
		password VARCHAR(255) NULL,
		nick_name VARCHAR(255) NULL,
		header_img VARCHAR(255) NULL,
		authority_id BIGINT UNSIGNED NOT NULL DEFAULT 888,
		phone VARCHAR(32) NULL,
		email VARCHAR(255) NULL,
		enable INT NOT NULL DEFAULT 1,
		PRIMARY KEY (id),
		UNIQUE KEY uk_sys_users_username (username)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,

	`CREATE TABLE admin_audit (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		admin_id INT UNSIGNED NOT NULL DEFAULT 0,
		admin_username VARCHAR(60) NOT NULL DEFAULT '',
		action VARCHAR(100) NOT NULL DEFAULT '',
		target_mid INT NULL,
		target_rid INT NULL,
		target_resource VARCHAR(60) NULL,
		target_id INT NULL,
		request_summary JSON NULL,
		success TINYINT UNSIGNED NOT NULL DEFAULT 1,
		error_code VARCHAR(60) NULL,
		ip_truncated VARCHAR(45) NOT NULL DEFAULT '',
		ua_category VARCHAR(20) NOT NULL DEFAULT 'unknown',
		created_at DATETIME(3) NOT NULL,
		PRIMARY KEY (id),
		KEY idx_created_at (created_at),
		KEY idx_admin_id (admin_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`,
}

// resetSchema drops and recreates the two tables so each scenario starts from a
// genuinely empty database.
func resetSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS admin_audit`,
		`DROP TABLE IF EXISTS sys_users`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("drop table: %v", err)
		}
	}
	for _, stmt := range schemaStatements {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
}

func inputFor(username string) cmsbootstrap.Input {
	return cmsbootstrap.Input{
		Username:     username,
		PasswordHash: "bcrypt-synthetic-hash",
		NickName:     "Super Admin",
		HeaderImg:    "",
		Phone:        "",
		Email:        "",
	}
}

func countSuperAdmins(t *testing.T, db *gorm.DB) int {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM sys_users WHERE authority_id = ? AND enable = ? AND deleted_at IS NULL`,
		cmsbootstrap.SuperAdminAuthorityID, cmsbootstrap.EnableNormal).Scan(&n).Error; err != nil {
		t.Fatalf("countSuperAdmins: %v", err)
	}
	return int(n)
}

func countAudit(t *testing.T, db *gorm.DB) int {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM admin_audit`).Scan(&n).Error; err != nil {
		t.Fatalf("countAudit: %v", err)
	}
	return int(n)
}

func querySuperAdminRow(t *testing.T, db *gorm.DB, username string) (authorityID uint, enable int, ok bool) {
	t.Helper()
	row := db.Raw(`SELECT authority_id, enable FROM sys_users WHERE username = ? AND deleted_at IS NULL`, username).Row()
	if err := row.Scan(&authorityID, &enable); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, false
		}
		t.Fatalf("querySuperAdminRow(%s): %v", username, err)
	}
	return authorityID, enable, true
}

// isDeadlock reports whether err is an InnoDB deadlock (1213, SQLSTATE 40001),
// the only error v11 DeadlockRetry::run retries.
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1213
}

// deadlockRetry is the v11 DeadlockRetry::run semantics (RETRY_LIMIT=3, small
// backoff, retry only deadlock 1213, duplicate-key 1062 passes through). It is
// the caller-side wrapper the bootstrap package documents as the wiring's job;
// this integration slice is that caller.
func deadlockRetry[T any](fn func() (T, error)) (T, error) {
	const limit = 3
	var zero T
	var lastErr error
	for attempt := 1; attempt <= limit; attempt++ {
		v, err := fn()
		if err == nil {
			return v, nil
		}
		lastErr = err
		if !isDeadlock(err) {
			return zero, err
		}
		if attempt < limit {
			time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
		}
	}
	return zero, lastErr
}

// serverStartEpoch derives the wall-clock second the MySQL server process
// started from its Uptime status counter, so the restart scenario can prove a
// new server process came up instead of trusting SHUTDOWN to have run.
func serverStartEpoch(ctx context.Context, db *sql.DB) (int64, error) {
	var name, uptimeStr string
	if err := db.QueryRowContext(ctx, `SHOW GLOBAL STATUS LIKE 'Uptime'`).Scan(&name, &uptimeStr); err != nil {
		return 0, err
	}
	uptime, err := strconv.ParseInt(uptimeStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse Uptime %q: %w", uptimeStr, err)
	}
	return time.Now().Unix() - uptime, nil
}

// waitForMySQL polls fresh probe connections until MySQL accepts one.
func waitForMySQL(ctx context.Context, cfg dbConfig) error {
	for {
		probe, err := openAppSQL(cfg)
		if err == nil {
			err = probe.PingContext(ctx)
			_ = probe.Close()
		}
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// waitForMySQLDown polls fresh probe connections until a ping fails, proving
// the server actually stopped accepting connections after SHUTDOWN.
func waitForMySQLDown(ctx context.Context, cfg dbConfig, timeout time.Duration) error {
	downCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		probeCtx, probeCancel := context.WithTimeout(downCtx, 2*time.Second)
		probe, err := openAppSQL(cfg)
		if err == nil {
			err = probe.PingContext(probeCtx)
			_ = probe.Close()
		}
		probeCancel()
		if err != nil {
			return nil
		}
		select {
		case <-downCtx.Done():
			return fmt.Errorf("mysql never stopped accepting connections within %s", timeout)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// TestF00 is the F00 domain entry for the first-super-admin closed loop. It
// fails (not skips) when the independent MySQL precondition is absent.
func TestF00(t *testing.T) {
	cfg := mustDBConfig(t)

	t.Run("first_initialization", func(t *testing.T) { testFirstInitialization(t, cfg) })
	t.Run("concurrent_conflict", func(t *testing.T) { testConcurrentConflict(t, cfg) })
	t.Run("restart_does_not_recreate", func(t *testing.T) { testRestartDoesNotRecreate(t, cfg) })
}

// testFirstInitialization verifies 首管初始化: the first Initialize on an empty
// database creates exactly one enabled super-admin and one system audit row.
func testFirstInitialization(t *testing.T, cfg dbConfig) {
	db := openAppDB(t, cfg)
	resetSchema(t, db)
	svc := cmsbootstrap.New(db)
	ctx := context.Background()

	res, err := svc.Initialize(ctx, inputFor("admin"))
	if err != nil {
		t.Fatalf("Initialize() err = %v, want nil", err)
	}
	if !res.Created {
		t.Fatal("首次初始化 Created = false, want true")
	}
	if res.AdminID == 0 {
		t.Fatal("首次初始化 AdminID = 0, want 非零")
	}
	if res.Username != "admin" {
		t.Fatalf("首次初始化 Username = %q, want admin", res.Username)
	}
	if n := countSuperAdmins(t, db); n != 1 {
		t.Fatalf("启用超管数 = %d, want 1", n)
	}
	authorityID, enable, ok := querySuperAdminRow(t, db, "admin")
	if !ok {
		t.Fatal("未找到 admin 行")
	}
	if authorityID != cmsbootstrap.SuperAdminAuthorityID {
		t.Fatalf("authority_id = %d, want %d", authorityID, cmsbootstrap.SuperAdminAuthorityID)
	}
	if enable != cmsbootstrap.EnableNormal {
		t.Fatalf("enable = %d, want %d", enable, cmsbootstrap.EnableNormal)
	}

	// 审计：首次建号写一行 system/admin:create。
	if n := countAudit(t, db); n != 1 {
		t.Fatalf("审计行数 = %d, want 1", n)
	}
	var adminID, targetID, success int
	var action, targetResource, summary string
	if err := db.Raw(`SELECT admin_id, action, target_resource, target_id, request_summary, success FROM admin_audit LIMIT 1`).
		Row().Scan(&adminID, &action, &targetResource, &targetID, &summary, &success); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if adminID != cmsbootstrap.AuditSystemAdminID {
		t.Fatalf("audit admin_id = %d, want %d", adminID, cmsbootstrap.AuditSystemAdminID)
	}
	if action != cmsbootstrap.AuditActionBootstrap {
		t.Fatalf("audit action = %q, want %q", action, cmsbootstrap.AuditActionBootstrap)
	}
	if targetResource != cmsbootstrap.AuditTargetResourceAdmin {
		t.Fatalf("audit target_resource = %q, want %q", targetResource, cmsbootstrap.AuditTargetResourceAdmin)
	}
	if targetID != int(res.AdminID) {
		t.Fatalf("audit target_id = %d, want %d", targetID, res.AdminID)
	}
	if success != 1 {
		t.Fatalf("audit success = %d, want 1", success)
	}
	// request_summary is a JSON column: MySQL re-serializes the stored value
	// with normalized whitespace ({"name": "admin"}), so compare the parsed
	// object semantically — the account name is present and no password/hash
	// is included — rather than by exact string.
	var gotSummary map[string]string
	if err := json.Unmarshal([]byte(summary), &gotSummary); err != nil {
		t.Fatalf("audit request_summary 不是合法 JSON: %q (%v)", summary, err)
	}
	if !reflect.DeepEqual(gotSummary, map[string]string{"name": "admin"}) {
		t.Fatalf("audit request_summary = %v, want {name:admin} (且不含口令/哈希)", gotSummary)
	}
}

// testConcurrentConflict verifies 并发冲突: many racing first-boot calls — both
// the same-username and the different-username cases — converge to exactly one
// super-admin and one audit row under real MySQL FOR UPDATE locking, with v11
// DeadlockRetry absorbing any InnoDB deadlock (1213).
func testConcurrentConflict(t *testing.T, cfg dbConfig) {
	ctx := context.Background()
	const goroutines = 8

	run := func(names func(i int) string) {
		t.Helper()
		db := openAppDB(t, cfg)
		resetSchema(t, db)
		svc := cmsbootstrap.New(db)

		results := make([]*cmsbootstrap.Result, goroutines)
		errs := make([]error, goroutines)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < goroutines; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				results[i], errs[i] = deadlockRetry(func() (*cmsbootstrap.Result, error) {
					return svc.Initialize(ctx, inputFor(names(i)))
				})
			}(i)
		}
		close(start)
		wg.Wait()

		created := 0
		for i := 0; i < goroutines; i++ {
			if errs[i] != nil {
				t.Fatalf("并发 Initialize(%d) 返回错误: %v", i, errs[i])
			}
			if results[i].Created {
				created++
			}
		}
		if created != 1 {
			t.Fatalf("并发初始化 Created 次数 = %d, want 1", created)
		}
		if n := countSuperAdmins(t, db); n != 1 {
			t.Fatalf("并发初始化后启用超管数 = %d, want 1", n)
		}
		if n := countAudit(t, db); n != 1 {
			t.Fatalf("并发初始化后审计行数 = %d, want 1", n)
		}
	}

	t.Run("same_username", func(t *testing.T) {
		run(func(i int) string { return "admin" })
	})
	t.Run("different_usernames", func(t *testing.T) {
		run(func(i int) string { return fmt.Sprintf("admin-%d", i) })
	})
}

// testRestartDoesNotRecreate verifies 数据库重启不重建首管: a genuine MySQL
// restart (root SHUTDOWN + restart=always + persistent volume) preserves the
// first super-admin, and re-initialization afterwards is idempotent — no second
// account, no extra audit row, even when the retried call uses another name.
func testRestartDoesNotRecreate(t *testing.T, cfg dbConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Phase A: first initialization on a fresh database.
	db := openAppDB(t, cfg)
	resetSchema(t, db)
	first, err := cmsbootstrap.New(db).Initialize(ctx, inputFor("admin"))
	if err != nil {
		t.Fatalf("首次 Initialize() err = %v", err)
	}
	if !first.Created {
		t.Fatal("首次初始化 Created = false, want true")
	}
	if countSuperAdmins(t, db) != 1 || countAudit(t, db) != 1 {
		t.Fatalf("首次初始化后超管=%d 审计=%d, want 1/1", countSuperAdmins(t, db), countAudit(t, db))
	}
	firstID := first.AdminID

	// Phase B: record the server start epoch, then close all handles so the
	// SHUTDOWN below has no stale connections.
	seed, err := openAppSQL(cfg)
	if err != nil {
		t.Fatalf("open seed connection: %v", err)
	}
	startBefore, err := serverStartEpoch(ctx, seed)
	if err != nil {
		t.Fatalf("read pre-restart server start time: %v", err)
	}
	_ = seed.Close()
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}

	// Phase C: trigger a real MySQL restart via the root account.
	root, err := openRootSQL(cfg)
	if err != nil {
		t.Fatalf("open root connection: %v", err)
	}
	_, _ = root.ExecContext(ctx, "SHUTDOWN")
	_ = root.Close()

	// Phase D: observe the server go down, then a new process come back. Both
	// are required so a skipped/failed SHUTDOWN cannot fake a completed restart.
	if err := waitForMySQLDown(ctx, cfg, 30*time.Second); err != nil {
		t.Fatalf("mysql did not stop after SHUTDOWN: %v", err)
	}
	if err := waitForMySQL(ctx, cfg); err != nil {
		t.Fatalf("mysql did not come back after restart: %v", err)
	}

	// Phase E: the first super-admin must survive the restart, and the new
	// server process must report a strictly later start time.
	verify, err := openAppSQL(cfg)
	if err != nil {
		t.Fatalf("open verify connection: %v", err)
	}
	defer verify.Close()
	startAfter, err := serverStartEpoch(ctx, verify)
	if err != nil {
		t.Fatalf("read post-restart server start time: %v", err)
	}
	if startAfter <= startBefore {
		t.Fatalf("mysql did not genuinely restart: startBefore=%d startAfter=%d", startBefore, startAfter)
	}

	db2 := openAppDB(t, cfg)
	svc2 := cmsbootstrap.New(db2)
	if n := countSuperAdmins(t, db2); n != 1 {
		t.Fatalf("重启后启用超管数 = %d, want 1 (重启不得丢首管)", n)
	}

	// Phase F: re-initialize with the same username — idempotent, no second
	// account, no extra audit row.
	second, err := svc2.Initialize(ctx, inputFor("admin"))
	if err != nil {
		t.Fatalf("重启后重复 Initialize() err = %v", err)
	}
	if second.Created {
		t.Fatal("重启后重复初始化 Created = true, want false")
	}
	if second.AdminID != firstID {
		t.Fatalf("重启后重复初始化 AdminID = %d, want %d", second.AdminID, firstID)
	}
	if n := countSuperAdmins(t, db2); n != 1 {
		t.Fatalf("重启后重复初始化多建超管: %d, want 1", n)
	}
	if n := countAudit(t, db2); n != 1 {
		t.Fatalf("重启后重复初始化多写审计: %d, want 1", n)
	}

	// Phase G: re-initialize with a different username — still returns the
	// surviving first super-admin and never mints a second one.
	third, err := svc2.Initialize(ctx, inputFor("root"))
	if err != nil {
		t.Fatalf("重启后换名 Initialize() err = %v", err)
	}
	if third.Created {
		t.Fatal("重启后换名初始化 Created = true, want false")
	}
	if third.Username != "admin" {
		t.Fatalf("重启后换名初始化应返回既有首管 admin, got %q", third.Username)
	}
	if n := countSuperAdmins(t, db2); n != 1 {
		t.Fatalf("重启后换名初始化后启用超管数 = %d, want 1", n)
	}
}
