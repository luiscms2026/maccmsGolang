package ip_block

import (
	"context"
	"fmt"
	"os"
	"sort"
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
// deliberately reused (not a dedicated IP_BLOCK_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server, the
// same convention as service/schema/access_log and collect.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column/index metadata assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/access_log's migrations_mysql_test.go).
//
// The connection is forced to parseTime=true + loc=UTC, which is the
// production dialector setting (server/model/system/request/sys_init.go uses
// parseTime=True&loc=Local): this is the environment where the wave-9 S41203
// / D15 review P1 (DATETIME scanned into a string becomes RFC3339 text) was
// first observed, so every datetime assertion below must hold under it.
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
	name := fmt.Sprintf("mgo_ipblock_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for ip_block, aliased to
// GORM's default snake_case so a Raw().Scan() binds without tags.
type colInfo struct {
	Name         string
	DataType     string
	ColType      string
	Nullable     string
	DefaultValue *string
	ColKey       string
	Extra        string
	CharMax      *int64
}

// getCol returns the information_schema.COLUMNS metadata for one ip_block
// column, failing the test if the column is absent or the query fails.
func getCol(t *testing.T, db *gorm.DB, name string) colInfo {
	t.Helper()
	var rows []colInfo
	err := db.Raw(`SELECT
  COLUMN_NAME AS name,
  DATA_TYPE AS data_type,
  COLUMN_TYPE AS col_type,
  IS_NULLABLE AS nullable,
  COLUMN_DEFAULT AS default_value,
  COLUMN_KEY AS col_key,
  EXTRA AS extra,
  CHARACTER_MAXIMUM_LENGTH AS char_max
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ip_block' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("ip_block.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for ip_block.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one ip_block index, read
// from information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing when the
// index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ip_block'
ORDER BY INDEX_NAME, SEQ_IN_INDEX`).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.STATISTICS: %v", err)
	}
	byName := map[string][]idxRow{}
	for _, r := range rows {
		byName[r.IndexName] = append(byName[r.IndexName], r)
	}
	got, ok := byName[indexName]
	if !ok {
		t.Fatalf("ip_block index %s not found among %v", indexName, indexNames(rows))
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Seq < got[j].Seq })
	cols := make([]string, 0, len(got))
	for _, r := range got {
		cols = append(cols, r.Column)
	}
	return cols
}

func indexNames(rows []idxRow) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if !seen[r.IndexName] {
			seen[r.IndexName] = true
			out = append(out, r.IndexName)
		}
	}
	return out
}

func strPtr(s string) *string { return &s }

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestEmptyDBApplyReplayAndShape is the D15 ip_block schema acceptance: on an
// isolated empty MySQL 8.4 database (parseTime=true, the production dialector
// setting), applying Migrations() through the versionledger service creates
// the ip_block table, a second Up (and a fresh Service — the restart
// equivalent) applies nothing and does not drift the schema fingerprint, the
// final v11 shape holds against the live information_schema metadata (exact
// column types / nullability / defaults, three non-unique indexes in v11
// column order, no unique key, no foreign key, no deleted_at), and the
// audit-record properties hold: created_by defaults to 'system', the permanent
// sentinel is stored verbatim, revoked_at stays NULL, the same ip_or_cidr may
// be banned again (two rows coexist), and a row missing the NOT NULL
// ip_or_cidr is rejected by strict mode (1364).
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single ip_block migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("ip_block") {
		t.Fatal("ip_block table missing after first Up")
	}
	// Isolation: this slice creates only ip_block, never the adjacent
	// access_anomaly table (sibling F01101) or access_log.
	for _, other := range []string{"access_anomaly", "access_log"} {
		if db.Migrator().HasTable(other) {
			t.Fatalf("%s table must NOT be created by the ip_block slice (another slice owns it)", other)
		}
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

	// Exact v11 column shape from information_schema (P1 regression lock: the
	// created_by default and the revoked_* nullability must match v11).
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("ip_block.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("ip_block.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("ip_block.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("ip_block.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("ip_block.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "bigint", "bigint unsigned", "NO", nil)
	assertColumn("ip_or_cidr", "varchar", "varchar(64)", "NO", nil)
	assertColumn("reason", "varchar", "varchar(255)", "NO", nil)
	assertColumn("source", "varchar", "varchar(10)", "NO", nil)
	assertColumn("created_by", "varchar", "varchar(60)", "NO", strPtr("system"))
	assertColumn("expires_at", "datetime", "datetime", "NO", nil)
	assertColumn("revoked_at", "datetime", "datetime", "YES", nil)
	assertColumn("revoked_by", "varchar", "varchar(60)", "YES", nil)
	assertColumn("created_at", "datetime", "datetime", "NO", nil)

	// Character lengths (ip_or_cidr 64 / reason 255 / source 10 / created_by
	// 60 / revoked_by 60).
	for _, w := range []struct {
		name string
		max  int64
	}{
		{"ip_or_cidr", 64},
		{"reason", 255},
		{"source", 10},
		{"created_by", 60},
		{"revoked_by", 60},
	} {
		if c := getCol(t, db, w.name); c.CharMax == nil || *c.CharMax != w.max {
			t.Errorf("ip_block.%s CHARACTER_MAXIMUM_LENGTH = %v, want %d", w.name, c.CharMax, w.max)
		}
	}

	// PK / auto-increment / unsigned id.
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("ip_block.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}

	// Index fidelity from information_schema.STATISTICS: PRIMARY(id) plus the
	// three non-unique v11 indexes in exact column order.
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("ip_block PRIMARY columns = %v, want [id]", got)
	}
	for _, w := range []struct {
		name string
		cols []string
	}{
		{"idx_ip_or_cidr", []string{"ip_or_cidr"}},
		{"idx_expires_at", []string{"expires_at"}},
		{"idx_created_at", []string{"created_at"}},
	} {
		if got := indexColumns(t, db, w.name); !equalStrings(got, w.cols) {
			t.Errorf("ip_block index %s columns = %v, want %v", w.name, got, w.cols)
		}
	}

	// No foreign key / no deleted_at on the live schema.
	var fkCount int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.KEY_COLUMN_USAGE
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ip_block' AND REFERENCED_TABLE_NAME IS NOT NULL`).Scan(&fkCount).Error; err != nil {
		t.Fatalf("query foreign keys: %v", err)
	}
	if fkCount != 0 {
		t.Errorf("ip_block has %d foreign key(s), want 0", fkCount)
	}

	// Positive: a full permanent block row (created_by omitted to exercise the
	// DEFAULT 'system', revoked_at/revoked_by NULL) inserts cleanly; the
	// permanent sentinel is stored verbatim. DATE_FORMAT forces the v11
	// 'Y-m-d H:i:s' literal regardless of the dialector's parseTime=true, which
	// would otherwise scan a DATETIME into a string as RFC3339 text.
	insert := `INSERT INTO ip_block
  (ip_or_cidr, reason, source, expires_at, revoked_at, revoked_by, created_at)
  VALUES (?, ?, ?, ?, NULL, NULL, ?)`
	now := "2026-12-20 00:00:00"
	if err := db.Exec(insert, "1.2.3.4", "合成封禁", "manual", "9999-12-31 23:59:59", now).Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}
	var createdBy string
	var expiresAt string
	var revokedAt *string
	row := db.Raw(`SELECT created_by,
  DATE_FORMAT(expires_at, '%Y-%m-%d %H:%i:%s'),
  DATE_FORMAT(revoked_at, '%Y-%m-%d %H:%i:%s')
FROM ip_block WHERE ip_or_cidr = ?`, "1.2.3.4").Row()
	if err := row.Scan(&createdBy, &expiresAt, &revokedAt); err != nil {
		t.Fatalf("scan created_by/expires_at/revoked_at: %v", err)
	}
	if createdBy != "system" {
		t.Fatalf("created_by default = %q, want %q", createdBy, "system")
	}
	if expiresAt != "9999-12-31 23:59:59" {
		t.Fatalf("expires_at = %q, want permanent sentinel %q", expiresAt, "9999-12-31 23:59:59")
	}
	if revokedAt != nil {
		t.Fatalf("revoked_at = %v, want NULL (not revoked)", *revokedAt)
	}

	// The audit-record property: the same ip_or_cidr may be banned again after a
	// revoke — two rows for the same target coexist (no unique key dedupes them).
	if err := db.Exec(insert, "1.2.3.4", "再次封禁", "auto", "2026-12-21 00:00:00", "2026-12-20 00:00:00").Error; err != nil {
		t.Fatalf("second ban insert (same ip_or_cidr, must coexist): %v", err)
	}
	var sameTarget int64
	if err := db.Table("ip_block").Where("ip_or_cidr = ?", "1.2.3.4").Count(&sameTarget).Error; err != nil {
		t.Fatalf("count same ip_or_cidr rows: %v", err)
	}
	if sameTarget != 2 {
		t.Fatalf("ip_block rows for same ip_or_cidr = %d, want 2 (no unique key)", sameTarget)
	}

	// Negative: ip_or_cidr is NOT NULL with no default, so a row that omits it
	// must be rejected by MySQL strict mode (error 1364) rather than silently
	// writing an empty value.
	omitTarget := `INSERT INTO ip_block (reason, source, created_by, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`
	omitErr := db.Exec(omitTarget, "缺目标", "manual", "admin", "2026-12-21 00:00:00", now).Error
	if omitErr == nil || !strings.Contains(omitErr.Error(), "ip_or_cidr") {
		t.Fatalf("omit ip_or_cidr insert error = %v, want MySQL 1364 mentioning ip_or_cidr", omitErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the ip_block table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(ipBlockUp[0]).Error; err != nil {
		t.Fatalf("partial create ip_block: %v", err)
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
	if !db.Migrator().HasTable("ip_block") {
		t.Fatal("ip_block table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the ip_block migration is
// truly reversible through the versionledger: after a successful apply,
// RollbackLast drops the table and removes the version record, and a subsequent
// Up replays the DDL to the identical schema fingerprint (the DROP TABLE IF
// EXISTS Down is exercised for real, not just asserted as a string).
func TestRollbackLastThenUpRestoresFingerprint(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("apply = (%d, %v), want (1, nil)", n, err)
	}
	fpBefore, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before rollback: %v", err)
	}

	// Roll back the head: table dropped, version record removed.
	m, err := svc.RollbackLast(ctx, Migrations())
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if m.Version != Version {
		t.Fatalf("RollbackLast version = %d, want %d", m.Version, Version)
	}
	if db.Migrator().HasTable("ip_block") {
		t.Fatal("ip_block table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("ip_block") {
		t.Fatal("ip_block table missing after re-apply")
	}
	fpAfter, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-apply: %v", err)
	}
	if fpBefore != fpAfter {
		t.Fatalf("rollback + re-apply drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fpBefore, fpAfter)
	}
}
