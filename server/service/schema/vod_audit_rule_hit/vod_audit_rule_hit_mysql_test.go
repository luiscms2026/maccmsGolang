package vod_audit_rule_hit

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and index assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/vod's vod_mysql_test.go).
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
	name := fmt.Sprintf("mgo_vod_audit_rule_hit_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayIndexAndRollback is the vod_audit_rule_hit schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates vod_audit_rule_hit, a second Up
// (and a fresh Service — the restart equivalent) applies nothing and does not
// drift the schema fingerprint, the final v11 shape (surrogate auto-increment
// PK id BIGINT UNSIGNED, no unique key beyond PRIMARY id, two non-unique
// indexes idx_rule_id_created_at / idx_created_at, no foreign key, no
// soft-delete column, no updated_at, created_at DATETIME NULL) holds against
// the live schema, the append-only nature is enforced (duplicate
// (rule_id, vod_id) rows are allowed), NULL rule_id/vod_id are rejected, and
// RollbackLast drops the table then a subsequent Up replays it to the
// identical fingerprint.
func TestEmptyDBApplyReplayIndexAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("vod_audit_rule_hit") {
		t.Fatal("vod_audit_rule_hit missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: 0 increment, no drift.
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

	// Restart: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	n3, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("restart Up: %v", err)
	}
	if n3 != 0 {
		t.Fatalf("restart Up applied = %d, want 0", n3)
	}
	fp3, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after restart: %v", err)
	}
	if fp1 != fp3 {
		t.Fatalf("restart drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}

	// Column fidelity: the v11 shape (8 columns, no soft-delete, no updated_at).
	cols, err := db.Migrator().ColumnTypes("vod_audit_rule_hit")
	if err != nil {
		t.Fatalf("ColumnTypes(vod_audit_rule_hit): %v", err)
	}
	for _, want := range ownedColumns {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("vod_audit_rule_hit.%s column missing: %v", want, colNames(cols))
		}
	}
	for _, bad := range []string{"deleted_at", "recycled_at", "updated_at"} {
		if _, ok := findColumn(cols, bad); ok {
			t.Fatalf("vod_audit_rule_hit.%s must not exist (append-only log, v11 未声明): %v", bad, colNames(cols))
		}
	}
	// id is the sole auto-increment surrogate PK (BIGINT UNSIGNED).
	autoincCount := 0
	for _, c := range cols {
		autoinc, _ := c.AutoIncrement()
		if autoinc {
			autoincCount++
			if !strings.EqualFold(c.Name(), "id") {
				t.Fatalf("vod_audit_rule_hit.%s is auto-increment; only id should be", c.Name())
			}
		}
	}
	if autoincCount != 1 {
		t.Fatalf("vod_audit_rule_hit auto-increment columns = %d, want exactly 1 (id)", autoincCount)
	}

	// Indexes: PK (id) is primary; idx_rule_id_created_at (rule_id, created_at)
	// and idx_created_at (created_at) are non-unique; no unique key beyond PK.
	idxs, err := db.Migrator().GetIndexes("vod_audit_rule_hit")
	if err != nil {
		t.Fatalf("GetIndexes(vod_audit_rule_hit): %v", err)
	}
	pkOK := false
	ruleIdxOK := false
	createdIdxOK := false
	seen := map[string]bool{}
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		unique, _ := ix.Unique()
		seen[ix.Name()] = true
		switch ix.Name() {
		case "PRIMARY":
			if primary && strings.EqualFold(ix.Columns()[0], "id") {
				pkOK = true
			}
		case "idx_rule_id_created_at":
			if unique {
				t.Fatalf("idx_rule_id_created_at must be non-unique: %+v", ix)
			}
			if len(ix.Columns()) == 2 &&
				strings.EqualFold(ix.Columns()[0], "rule_id") &&
				strings.EqualFold(ix.Columns()[1], "created_at") {
				ruleIdxOK = true
			}
		case "idx_created_at":
			if unique {
				t.Fatalf("idx_created_at must be non-unique: %+v", ix)
			}
			if len(ix.Columns()) == 1 && strings.EqualFold(ix.Columns()[0], "created_at") {
				createdIdxOK = true
			}
		default:
			if unique {
				t.Fatalf("vod_audit_rule_hit has an unexpected unique index %s (v11 has none beyond PRIMARY): %+v", ix.Name(), ix)
			}
		}
	}
	if !pkOK {
		t.Fatalf("vod_audit_rule_hit primary key is not (id): %v", idxs)
	}
	if !ruleIdxOK {
		t.Fatalf("vod_audit_rule_hit.idx_rule_id_created_at (rule_id, created_at) not found among %v", idxs)
	}
	if !createdIdxOK {
		t.Fatalf("vod_audit_rule_hit.idx_created_at (created_at) not found among %v", idxs)
	}

	// Default-value insert shape: a minimal insert (rule_id, vod_id only) must
	// land the v11 defaults — rule_name '', action 0, vod_name '', remark '',
	// created_at NULL — with id auto-incremented.
	if err := db.Exec(`INSERT INTO vod_audit_rule_hit (rule_id, vod_id) VALUES (1, 1)`).Error; err != nil {
		t.Fatalf("insert minimal vod_audit_rule_hit row: %v", err)
	}
	var got struct {
		ID       uint64
		RuleID   uint32
		RuleName string
		Action   uint8
		VodID    uint32
		VodName  string
		Remark   string
		Created  *time.Time
	}
	if err := db.Raw(
		`SELECT id, rule_id, rule_name, action, vod_id, vod_name, remark, created_at FROM vod_audit_rule_hit WHERE rule_id = 1 AND vod_id = 1`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal vod_audit_rule_hit row: %v", err)
	}
	if got.ID == 0 || got.RuleID != 1 || got.RuleName != "" || got.Action != 0 ||
		got.VodID != 1 || got.VodName != "" || got.Remark != "" || got.Created != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want id>0 rule_id=1 rule_name='' action=0 vod_id=1 vod_name='' remark='' created_at=NULL)", got)
	}

	// Positive: the table is an append-only log — multiple rows with the same
	// (rule_id, vod_id) are allowed (no unique key beyond PRIMARY id), and a
	// fully-populated row (with created_at set) inserts fine.
	seedRows := []string{
		`INSERT INTO vod_audit_rule_hit (rule_id, rule_name, action, vod_id, vod_name, remark) VALUES (1, 'r', 1, 1, 'v', 'x')`,
		`INSERT INTO vod_audit_rule_hit (rule_id, rule_name, action, vod_id, vod_name, remark, created_at) VALUES (1, 'r', 2, 1, 'v', 'y', '2026-12-20 00:00:00')`,
		`INSERT INTO vod_audit_rule_hit (rule_id, vod_id) VALUES (2, 3)`,
	}
	for _, s := range seedRows {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed insert %q: %v", s, err)
		}
	}
	var sameKey int64
	if err := db.Raw(`SELECT COUNT(*) FROM vod_audit_rule_hit WHERE rule_id = 1 AND vod_id = 1`).Scan(&sameKey).Error; err != nil {
		t.Fatalf("count same-key rows: %v", err)
	}
	if sameKey != 3 {
		t.Fatalf("append-only log rows for (rule_id=1, vod_id=1) = %d, want 3 (no unique key beyond PRIMARY id)", sameKey)
	}

	// Negative: NULL rule_id / vod_id are rejected (NOT NULL columns).
	for _, s := range []string{
		`INSERT INTO vod_audit_rule_hit (rule_id, vod_id) VALUES (NULL, 1)`,
		`INSERT INTO vod_audit_rule_hit (rule_id, vod_id) VALUES (1, NULL)`,
	} {
		if err := db.Exec(s).Error; err == nil {
			t.Fatalf("NULL not-null-column insert %q succeeded, want MySQL 1048", s)
		}
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("vod_audit_rule_hit") {
		t.Fatal("vod_audit_rule_hit still exists after RollbackLast")
	}
	n4, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("replay Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("replay Up applied = %d, want 1", n4)
	}
	fp4, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback replay: %v", err)
	}
	if fp1 != fp4 {
		t.Fatalf("rollback+replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp4)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left the `vod_audit_rule_hit` table created but no
// ledger row must self-heal on the next Up — the reentrant CREATE TABLE IF NOT
// EXISTS re-runs without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(vodAuditRuleHitTableUp[0]).Error; err != nil {
		t.Fatalf("partial create vod_audit_rule_hit: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS) and the ledger row is applied.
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

func colNames(cols []gorm.ColumnType) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name())
	}
	return out
}

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
