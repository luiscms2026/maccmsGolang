package aimemberquotaledger

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// skipMsg is the reason recorded when the isolated synthetic MySQL instance is
// not configured; the gate keeps the unit run green without a MySQL while the
// container run (MYSQL_DSN set) executes every assertion for real. MYSQL_DSN is
// deliberately reused (not a dedicated AIMEMBERQUOTALEDGER_TEST_MYSQL_DSN)
// because the integration snapshot harness (docs/reference/logs/continuous/*/verify.sh)
// exports MYSQL_DSN for the whole server module and treats any skip as a
// failure — a dedicated env var would silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and refund-once assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/themedisplay's themedisplay_mysql_test.go).
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip(skipMsg)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MYSQL_DSN: %v", err)
	}
	if cfg.DBName != "" {
		t.Fatalf("MYSQL_DSN must be a server-level DSN without a database name (ending in '/'), got %q", cfg.DBName)
	}

	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("mgo_aimemberquotaledger_schema_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"

	db, err := gorm.Open(gormmysql.Open(cfg.FormatDSN()), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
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

// resetEmpty drops any prior ai_member_quota_ledger / schema_migrations so the
// test starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ai_member_quota_ledger`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndRefundOnce is the D14 schema acceptance: on an isolated
// empty MySQL 8.4 database, applying Migrations() through the versionledger
// service creates the ai_member_quota_ledger table with all 10 columns and no
// deleted_at, a second Up (and a fresh Service — the restart equivalent)
// applies nothing and does not drift the schema fingerprint, the two KEY
// indexes exist, the nullable/default column shape is preserved, and the
// status conditional-update refund contract holds: the first refund flips a
// charged row 1→2 and sets refunded_at, a repeated refund affects 0 rows
// (refund once only, AiMemberQuotaService::refund).
func TestEmptyDBReplayAndRefundOnce(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("ai_member_quota_ledger") {
		t.Fatal("ai_member_quota_ledger table missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: the second Up applies nothing and the schema does not drift.
	n2, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}

	// Restart equivalent: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	if n3, err := svc2.Up(ctx, Migrations()); err != nil || n3 != 0 {
		t.Fatalf("restart Up = (%d, %v), want (0, nil)", n3, err)
	}

	// Ledger consistency: exactly one version row, with the right version/name.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// Column-shape verification: every owned column exists, and deleted_at does
	// not (14-ai.md:36 硬删除 + 条件更新幂等, no soft delete).
	cols, err := db.Migrator().ColumnTypes("ai_member_quota_ledger")
	if err != nil {
		t.Fatalf("ColumnTypes(ai_member_quota_ledger): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{
		"id", "user_id", "day", "purpose", "amount",
		"ref_type", "ref_id", "status", "created_at", "refunded_at",
	} {
		if !present[col] {
			t.Errorf("ai_member_quota_ledger missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ai_member_quota_ledger must have no deleted_at (14-ai.md:36 无软删除)")
	}

	// Index verification: idx_user_created and idx_ref exist as plain (non-unique)
	// KEYs; the only unique constraint is the PK (id).
	idxs, err := db.Migrator().GetIndexes("ai_member_quota_ledger")
	if err != nil {
		t.Fatalf("GetIndexes(ai_member_quota_ledger): %v", err)
	}
	seen := make(map[string]bool, len(idxs))
	for _, ix := range idxs {
		seen[ix.Name()] = true
		if ix.Name() != "PRIMARY" {
			if unique, _ := ix.Unique(); unique {
				t.Fatalf("non-primary index %q must not be unique (v11 KEY, not UNIQUE): %+v", ix.Name(), ix)
			}
		}
	}
	for _, want := range []string{"idx_user_created", "idx_ref"} {
		if !seen[want] {
			t.Fatalf("index %q not found among %v", want, idxs)
		}
	}

	// Nullable/default column shape: a charge row may omit ref_type / ref_id /
	// refunded_at and must land with status defaulting to 1 (charged), and the
	// nullable columns stay NULL — mirroring AiMemberQuotaService::charge which
	// only writes ref_type/ref_id when the caller passes them.
	if err := db.Exec(
		`INSERT INTO ai_member_quota_ledger (user_id, day, purpose, amount, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		42, 20261216, "ai_image", 1, "2026-12-16 00:00:00",
	).Error; err != nil {
		t.Fatalf("insert charged row (ref_type/ref_id omitted): %v", err)
	}
	var id int64
	var status int
	var refType, refID, refundedAt interface{}
	if err := db.Raw(
		`SELECT id, status, ref_type, ref_id, refunded_at FROM ai_member_quota_ledger WHERE user_id = ? AND day = ?`,
		42, 20261216,
	).Row().Scan(&id, &status, &refType, &refID, &refundedAt); err != nil {
		t.Fatalf("read charged row: %v", err)
	}
	if id <= 0 {
		t.Fatalf("charged row id = %d, want a positive auto-increment id", id)
	}
	if status != 1 {
		t.Fatalf("charged row status = %d, want 1 (DEFAULT 1 = 已扣)", status)
	}
	if refType != nil || refID != nil || refundedAt != nil {
		t.Fatalf("omitted nullable columns must be NULL, got ref_type=%v ref_id=%v refunded_at=%v", refType, refID, refundedAt)
	}

	// Refund contract (mirrors AiMemberQuotaService::refund): the first
	// conditional update flips status 1→2 and sets refunded_at; a repeated
	// update affects 0 rows (refund once only).
	now := "2026-12-16 00:05:00"
	res := db.Exec(`UPDATE ai_member_quota_ledger SET status = 2, refunded_at = ? WHERE id = ? AND status = 1`, now, id)
	if res.Error != nil {
		t.Fatalf("first refund: %v", res.Error)
	}
	if res.RowsAffected != 1 {
		t.Fatalf("first refund affected %d rows, want 1", res.RowsAffected)
	}

	res = db.Exec(`UPDATE ai_member_quota_ledger SET status = 2, refunded_at = ? WHERE id = ? AND status = 1`, now, id)
	if res.Error != nil {
		t.Fatalf("second (repeated) refund: %v", res.Error)
	}
	if res.RowsAffected != 0 {
		t.Fatalf("repeated refund affected %d rows, want 0 (只退一次)", res.RowsAffected)
	}

	// Read back with DATE_FORMAT so the comparison is string-shaped and immune
	// to the ParseTime=true driver returning a time.Time for the DATETIME column.
	var finalStatus int
	var finalRefundedAt string
	if err := db.Raw(`SELECT status, DATE_FORMAT(refunded_at, '%Y-%m-%d %H:%i:%s') FROM ai_member_quota_ledger WHERE id = ?`, id).Row().Scan(&finalStatus, &finalRefundedAt); err != nil {
		t.Fatalf("read refunded row: %v", err)
	}
	if finalStatus != 2 || finalRefundedAt != now {
		t.Fatalf("after refund status/refunded_at = (%d, %q), want (2, %q)", finalStatus, finalRefundedAt, now)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left ai_member_quota_ledger created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// statement re-runs without error and the ledger version is applied, ending in
// the identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(aiMemberQuotaLedgerUp[0]).Error; err != nil {
		t.Fatalf("partial create ai_member_quota_ledger: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS) and the ledger version is applied.
	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovery Up applied = %d, want 1", n)
	}
	var after int64
	_ = db.Table("schema_migrations").Count(&after)
	if after != 1 {
		t.Fatalf("ledger rows after self-heal = %d, want 1", after)
	}

	// And a final Up is a clean 0-increment (idempotent after recovery).
	if n2, err := svc.Up(ctx, Migrations()); err != nil || n2 != 0 {
		t.Fatalf("post-recovery Up = (%d, %v), want (0, nil)", n2, err)
	}
}
