package vod_audit_rule

import (
	"context"
	"fmt"
	"os"
	"strings"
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
// deliberately reused (not a dedicated VOD_AUDIT_RULE_TEST_MYSQL_DSN) because
// the integration snapshot harness exports MYSQL_DSN for the whole server
// module and treats any skip as a failure — a dedicated env var would silently
// skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and vod_audit_rule-shape assertions"

// vodAuditRuleColumns is the authoritative vod_audit_rule column list (v11
// final shape; no ALTER touches vod_audit_rule, so the CREATE already carries
// every column).
var vodAuditRuleColumns = []string{
	"id", "name", "type", "pattern", "action", "remark", "status", "sort",
	"created_at", "updated_at",
}

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/vod's vod_mysql_test.go and
// service/schema/downloader's downloader_mysql_test.go).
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
	name := fmt.Sprintf("mgo_vod_audit_rule_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior vod_audit_rule / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS vod_audit_rule`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D02 vod_audit_rule schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the vod_audit_rule table with all 10 columns
// (no deleted_at, no UNIQUE KEY beyond the PRIMARY id, and a non-unique
// idx_status_sort); a second Up (and a fresh Service — the restart equivalent)
// applies nothing and does not drift the schema fingerprint; a full row inserts
// cleanly, defaults (action=2/status=1/sort=0) hold, a NULL name and an
// over-long type are rejected, and the signed sort accepts a negative value.
func TestEmptyDBReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("vod_audit_rule") {
		t.Fatal("vod_audit_rule table missing after first Up")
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
	// not (v11 无软删除).
	cols, err := db.Migrator().ColumnTypes("vod_audit_rule")
	if err != nil {
		t.Fatalf("ColumnTypes(vod_audit_rule): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range vodAuditRuleColumns {
		if !present[col] {
			t.Errorf("vod_audit_rule missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("vod_audit_rule must have no deleted_at (v11 无软删除)")
	}

	// Column fidelity: id INT UNSIGNED, name/type/pattern/remark VARCHAR,
	// action/status TINYINT UNSIGNED, sort INT (signed), created_at/updated_at
	// DATETIME nullable.
	for name, wantType := range map[string]string{
		"id":      "INT",
		"name":    "VARCHAR",
		"type":    "VARCHAR",
		"pattern": "VARCHAR",
		"action":  "TINYINT",
		"remark":  "VARCHAR",
		"status":  "TINYINT",
		"sort":    "INT",
	} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("vod_audit_rule.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), wantType) {
			t.Errorf("vod_audit_rule.%s type = %s, want %s", name, ct.DatabaseTypeName(), wantType)
		}
	}
	// created_at / updated_at are DATETIME and nullable (v11 datetime null).
	for _, name := range []string{"created_at", "updated_at"} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("vod_audit_rule.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), "DATETIME") {
			t.Errorf("vod_audit_rule.%s type = %s, want DATETIME", name, ct.DatabaseTypeName())
		}
		nullable, _ := ct.Nullable()
		if !nullable {
			t.Errorf("vod_audit_rule.%s not nullable (DATETIME column must be NULL-able)", name)
		}
	}

	// Index verification: the only unique key is the PRIMARY id; idx_status_sort
	// is present and non-unique.
	idxs, err := db.Migrator().GetIndexes("vod_audit_rule")
	if err != nil {
		t.Fatalf("GetIndexes(vod_audit_rule): %v", err)
	}
	idxStatusSortOK := false
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "PRIMARY":
			// the surrogate PK; allowed (and must be unique).
		case "idx_status_sort":
			if unique {
				t.Fatalf("vod_audit_rule idx_status_sort is UNIQUE, want ordinary (v11 declares KEY idx_status_sort)")
			}
			idxStatusSortOK = true
		default:
			if unique {
				t.Fatalf("vod_audit_rule unexpected unique index %s (v11 declares no UK beyond PRIMARY id)", ix.Name())
			}
			t.Fatalf("vod_audit_rule unexpected index %s", ix.Name())
		}
	}
	if !idxStatusSortOK {
		t.Fatalf("idx_status_sort index not found among %v", idxs)
	}

	// Full-row insert (8 non-id columns; created_at/updated_at are nullable and
	// bound here as literals).
	insert := `INSERT INTO vod_audit_rule
  (name, type, pattern, action, remark, status, sort, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`

	if err := db.Exec(insert,
		"标题关键词拦截", "title_keyword", "广告|博彩", 2, "命中标题关键词", 1, 1,
		"2026-12-19 00:00:00", "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive full insert: %v", err)
	}

	// Defaults: a fresh row carries the v11 defaults (action=2, status=1,
	// sort=0, name/type/pattern/remark empty string).
	var got struct {
		Action uint8
		Status uint8
		Sort   int32
	}
	if err := db.Table("vod_audit_rule").
		Select("action, status, sort").
		Where("name = ?", "标题关键词拦截").Take(&got).Error; err != nil {
		t.Fatalf("read probe row: %v", err)
	}
	if got.Action != 2 || got.Status != 1 || got.Sort != 1 {
		t.Fatalf("vod_audit_rule probe row drifted: action=%d status=%d sort=%d, want action=2 status=1 sort=1", got.Action, got.Status, got.Sort)
	}

	// Minimal row: only name supplied — the other columns pick up their v11
	// defaults (type=title_keyword, action=2, status=1, sort=0, pattern/remark
	// empty string).
	if err := db.Exec(`INSERT INTO vod_audit_rule (name) VALUES ('图片空检测')`).Error; err != nil {
		t.Fatalf("insert minimal row: %v", err)
	}
	var defaults struct {
		Type    string
		Action  uint8
		Status  uint8
		Sort    int32
		Pattern string
		Remark  string
	}
	if err := db.Table("vod_audit_rule").Where("name = ?", "图片空检测").Take(&defaults).Error; err != nil {
		t.Fatalf("read defaults row: %v", err)
	}
	if defaults.Type != "title_keyword" || defaults.Action != 2 || defaults.Status != 1 || defaults.Sort != 0 || defaults.Pattern != "" || defaults.Remark != "" {
		t.Fatalf("vod_audit_rule defaults drifted: type=%q action=%d status=%d sort=%d pattern=%q remark=%q, want type=title_keyword action=2 status=1 sort=0 pattern= remark=",
			defaults.Type, defaults.Action, defaults.Status, defaults.Sort, defaults.Pattern, defaults.Remark)
	}

	// Signed sort: a negative sort value must be accepted (v11 `sort` is a
	// SIGNED integer, not unsigned).
	if err := db.Exec(`INSERT INTO vod_audit_rule (name, sort) VALUES ('负排序', -5)`).Error; err != nil {
		t.Fatalf("negative sort insert: %v (v11 sort is SIGNED INT)", err)
	}
	var negSort int32
	if err := db.Table("vod_audit_rule").Select("sort").Where("name = ?", "负排序").Take(&negSort).Error; err != nil {
		t.Fatalf("read negative sort row: %v", err)
	}
	if negSort != -5 {
		t.Fatalf("negative sort drifted: %d, want -5", negSort)
	}

	// Negative 1: name is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO vod_audit_rule (name) VALUES (NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL name insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: type is VARCHAR(20) — a 21-character value must be rejected
	// by strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO vod_audit_rule (name, type) VALUES ('x', 'abcdefghijklmnopqrstu')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long type insert error = %v, want MySQL 1406 data too long", err)
	}

	// Negative 3: action is TINYINT UNSIGNED (max 255) — 256 must be rejected
	// as out of range (MySQL 1264), proving the unsigned width is enforced.
	if err := db.Exec(`INSERT INTO vod_audit_rule (name, action) VALUES ('y', 256)`).Error; err == nil || !strings.Contains(err.Error(), "Out of range") {
		t.Fatalf("out-of-range action insert error = %v, want MySQL 1264 out of range", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("vod_audit_rule") {
		t.Fatal("vod_audit_rule table still present after RollbackLast")
	}
	if n4, err := svc.Up(ctx, Migrations()); err != nil || n4 != 1 {
		t.Fatalf("Up after rollback = (%d, %v), want (1, nil)", n4, err)
	}
	if !db.Migrator().HasTable("vod_audit_rule") {
		t.Fatal("vod_audit_rule table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left vod_audit_rule created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(vodAuditRuleTableUp[0]).Error; err != nil {
		t.Fatalf("partial create vod_audit_rule: %v", err)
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
	if !db.Migrator().HasTable("vod_audit_rule") {
		t.Fatal("vod_audit_rule table missing after self-heal")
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

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
