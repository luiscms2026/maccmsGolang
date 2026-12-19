package alert_rule

import (
	"context"
	"database/sql"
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
// deliberately reused (not a dedicated ALERTRULE_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module and
// treats any skip as a failure — a dedicated env var would silently skip there.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column-shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention.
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
	name := fmt.Sprintf("mgo_alert_rule_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior alert_rule / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS alert_rule`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndColumnShape is the D15 schema acceptance: on an isolated
// empty MySQL 8.4 database, applying Migrations() through the versionledger
// service creates the alert_rule table with all 25 final columns and no
// deleted_at, a second Up (and a fresh Service — the restart equivalent)
// applies nothing and does not drift the schema fingerprint, the KEY
// idx_alert_rule_enabled exists, and the DECIMAL(18,4) threshold/last_value
// columns round-trip a 4-decimal value and a NULL last_value exactly.
func TestEmptyDBReplayAndColumnShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single alert_rule migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("alert_rule") {
		t.Fatal("alert_rule table missing after first Up")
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
	// not (v11 无软删除), and the pre-#747 removed columns are gone.
	cols, err := db.Migrator().ColumnTypes("alert_rule")
	if err != nil {
		t.Fatalf("ColumnTypes(alert_rule): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{
		"id", "name", "metric", "aggregate", "tag",
		"window_minutes", "comparator", "threshold", "severity",
		"for_minutes", "silence_minutes", "recover_minutes", "channels",
		"channel_target", "detect_mode", "detect_param", "enabled",
		"source", "last_value", "last_evaluated_at", "created_at", "updated_at",
		"pending_since", "pending_last_hit", "recover_since",
	} {
		if !present[col] {
			t.Errorf("alert_rule missing column %q", col)
		}
	}
	for _, gone := range []string{
		"deleted_at", "consecutive_required", "cooldown_seconds", "channel",
		"state", "consecutive_count", "last_trigger_notified_at", "last_recover_notified_at",
	} {
		if present[gone] {
			t.Errorf("alert_rule must not have column %q (v11 final shape)", gone)
		}
	}

	// Index verification: idx_alert_rule_enabled exists.
	idxs, err := db.Migrator().GetIndexes("alert_rule")
	if err != nil {
		t.Fatalf("GetIndexes(alert_rule): %v", err)
	}
	seen := make(map[string]bool, len(idxs))
	for _, ix := range idxs {
		seen[ix.Name()] = true
	}
	if !seen["idx_alert_rule_enabled"] {
		t.Fatalf("index idx_alert_rule_enabled not found among %v", idxs)
	}

	// DECIMAL(18,4) round-trip: a 4-decimal threshold and a NULL last_value are
	// stored and read back exactly (v11 promoted both from INT to DECIMAL in
	// issue #747).
	insert := `INSERT INTO alert_rule
	  (name, metric, aggregate, tag, window_minutes, comparator, threshold,
	   severity, for_minutes, silence_minutes, recover_minutes, channels,
	   channel_target, detect_mode, detect_param, enabled, source,
	   ` + "`last_value`" + `, last_evaluated_at, created_at, updated_at,
	   pending_since, pending_last_hit, recover_since)
	  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	now := "2026-12-16 00:00:00"
	if err := db.Exec(insert,
		"合成告警规则", "http_error", "count", "", 5, "gt", "20.5000",
		2, 3, 30, 3, "notify", "", "threshold", "", 1, "metric",
		nil, nil, now, now,
		0, 0, 0,
	).Error; err != nil {
		t.Fatalf("insert alert_rule: %v", err)
	}

	var threshold sql.NullString
	var lastValue sql.NullString
	row := db.Raw("SELECT threshold, `last_value` FROM alert_rule WHERE name = ?", "合成告警规则").Row()
	if err := row.Scan(&threshold, &lastValue); err != nil {
		t.Fatalf("scan threshold/last_value: %v", err)
	}
	if !threshold.Valid || threshold.String != "20.5000" {
		t.Fatalf("threshold round-trip = %v, want %q (DECIMAL(18,4) 保精度)", threshold, "20.5000")
	}
	if lastValue.Valid {
		t.Fatalf("last_value = %v, want NULL (从未评估过为 NULL)", lastValue)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left alert_rule created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(alertRuleUp[0]).Error; err != nil {
		t.Fatalf("partial create alert_rule: %v", err)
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
