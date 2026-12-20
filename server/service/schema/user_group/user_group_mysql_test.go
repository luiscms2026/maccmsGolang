package user_group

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and user_group-shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/coupon_user's coupon_user_mysql_test.go).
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
	name := fmt.Sprintf("mgo_user_group_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for user_group, aliased to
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

// getCol returns the information_schema.COLUMNS metadata for one user_group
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
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("user_group.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for user_group.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one user_group index, read
// from information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing when the
// index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group'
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
		t.Fatalf("user_group index %s not found among %v", indexName, indexNames(rows))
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

// TestEmptyDBApplyReplayAndShape is the D08 user_group schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the user_group table, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the final v11 shape holds against the live
// information_schema metadata (all 16 columns with exact types / nullability /
// defaults, points_exempt merged after popedom, PRIMARY KEY + idx_status, no
// unique key), and the table accepts the v11 default-group rows (JSON
// type_rules/popedom, points_exempt=1 for the VIP group).
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single user_group migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("user_group") {
		t.Fatal("user_group table missing after first Up")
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
	// points_exempt boolean must be signed tinyint(1), not tinyint unsigned).
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("user_group.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("user_group.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("user_group.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("user_group.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("user_group.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "smallint", "smallint unsigned", "NO", nil)
	assertColumn("name", "varchar", "varchar(30)", "NO", strPtr(""))
	assertColumn("status", "tinyint", "tinyint unsigned", "NO", strPtr("1"))
	assertColumn("type_rules", "json", "json", "YES", nil)
	assertColumn("popedom", "json", "json", "YES", nil)
	assertColumn("points_exempt", "tinyint", "tinyint(1)", "NO", strPtr("0"))
	assertColumn("points_day", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("points_week", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("points_month", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("points_year", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("points_free", "tinyint", "tinyint unsigned", "NO", strPtr("0"))
	assertColumn("activity_points", "json", "json", "YES", nil)
	assertColumn("activity_start_at", "json", "json", "YES", nil)
	assertColumn("activity_end_at", "json", "json", "YES", nil)
	assertColumn("created_at", "datetime", "datetime", "YES", nil)
	assertColumn("updated_at", "datetime", "datetime", "YES", nil)

	// The whole 16-column set is present (no extra columns, no missing ones).
	var all []string
	if err := db.Raw(`SELECT COLUMN_NAME AS name FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group' ORDER BY ORDINAL_POSITION`).Pluck("name", &all).Error; err != nil {
		t.Fatalf("list user_group columns: %v", err)
	}
	if len(all) != len(userGroupColumns) {
		t.Errorf("user_group column count = %d (%v), want %d (%v)", len(all), all, len(userGroupColumns), userGroupColumns)
	} else {
		for i := range userGroupColumns {
			if all[i] != userGroupColumns[i] {
				t.Errorf("user_group column[%d] = %q, want %q (final order incl. merged points_exempt)", i, all[i], userGroupColumns[i])
			}
		}
	}

	// id is the unsigned smallint auto-increment primary key.
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("user_group.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}
	// points_exempt must be signed tinyint(1) (v11 Phinx boolean), not unsigned.
	if c := getCol(t, db, "points_exempt"); strings.Contains(strings.ToLower(c.ColType), "unsigned") {
		t.Errorf("user_group.points_exempt COLUMN_TYPE = %q, must be signed tinyint(1) (v11 boolean), not unsigned", c.ColType)
	}
	// name is varchar(30).
	if n := getCol(t, db, "name"); n.CharMax == nil || *n.CharMax != 30 {
		t.Errorf("user_group.name CHARACTER_MAXIMUM_LENGTH = %v, want 30", n.CharMax)
	}

	// Index fidelity: PRIMARY(id) plus the single non-unique idx_status(status).
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("user_group PRIMARY columns = %v, want [id]", got)
	}
	if got := indexColumns(t, db, "idx_status"); !equalStrings(got, []string{"status"}) {
		t.Errorf("user_group index idx_status columns = %v, want [status]", got)
	}
	// No unique key besides PRIMARY (v11 declares none on user_group).
	var uniq int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group' AND NON_UNIQUE = 0`).Scan(&uniq).Error; err != nil {
		t.Fatalf("count unique indexes: %v", err)
	}
	if uniq != 1 {
		t.Errorf("user_group unique index count = %d, want 1 (PRIMARY only)", uniq)
	}

	// Positive: the three v11 default groups insert with JSON rules/popedom and
	// the VIP group carries points_exempt=1; two groups may share the same name
	// (no unique key on name).
	inserts := []string{
		`INSERT INTO user_group (id, name, status, type_rules, popedom, points_exempt, points_free, created_at, updated_at) VALUES (1, '游客', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 0, 1, NOW(), NOW())`,
		`INSERT INTO user_group (id, name, status, type_rules, popedom, points_exempt, points_free, created_at, updated_at) VALUES (2, '默认会员', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 0, 0, NOW(), NOW())`,
		`INSERT INTO user_group (id, name, status, type_rules, popedom, points_exempt, points_free, points_day, points_month, points_year, created_at, updated_at) VALUES (3, 'VIP', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 1, 0, 100, 1000, 10000, NOW(), NOW())`,
	}
	for i, stmt := range inserts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("default group insert %d: %v", i, err)
		}
	}
	var vipExempt int
	if err := db.Raw(`SELECT points_exempt FROM user_group WHERE id = 3`).Scan(&vipExempt).Error; err != nil {
		t.Fatalf("read VIP points_exempt: %v", err)
	}
	if vipExempt != 1 {
		t.Errorf("VIP group points_exempt = %d, want 1", vipExempt)
	}
	// Same name is allowed (no unique key on name).
	if err := db.Exec(`INSERT INTO user_group (id, name, status, created_at, updated_at) VALUES (10, '游客', 1, NOW(), NOW())`).Error; err != nil {
		t.Fatalf("same-name group insert (no unique name key): %v", err)
	}
	var n int64
	if err := db.Table("user_group").Count(&n).Error; err != nil {
		t.Fatalf("count user_group: %v", err)
	}
	if n != 4 {
		t.Fatalf("user_group row count = %d, want 4", n)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the user_group table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(userGroupUp[0]).Error; err != nil {
		t.Fatalf("partial create user_group: %v", err)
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
	if !db.Migrator().HasTable("user_group") {
		t.Fatal("user_group table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the user_group migration is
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
	if db.Migrator().HasTable("user_group") {
		t.Fatal("user_group table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("user_group") {
		t.Fatal("user_group table missing after re-apply")
	}
	fpAfter, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-apply: %v", err)
	}
	if fpBefore != fpAfter {
		t.Fatalf("rollback + re-apply drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fpBefore, fpAfter)
	}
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
