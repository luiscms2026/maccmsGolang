package vod

import (
	"context"
	"errors"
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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column/index metadata assertions"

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
	name := fmt.Sprintf("mgo_vod_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for vod, aliased to GORM's
// default snake_case so a Raw().Scan() binds without tags.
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

// getCol returns the information_schema.COLUMNS metadata for one vod column,
// failing the test if the column is absent or the query fails.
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
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'vod' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("vod.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for vod.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
	NonUnique int    `gorm:"column:non_unique"`
}

// indexColumns returns the ordered column list for one vod index, read from
// information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing when the index
// is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	rows := allIndexRows(t, db)
	byName := map[string][]idxRow{}
	for _, r := range rows {
		byName[r.IndexName] = append(byName[r.IndexName], r)
	}
	got, ok := byName[indexName]
	if !ok {
		t.Fatalf("vod index %s not found among %v", indexName, indexNames(rows))
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Seq < got[j].Seq })
	cols := make([]string, 0, len(got))
	for _, r := range got {
		cols = append(cols, r.Column)
	}
	return cols
}

func allIndexRows(t *testing.T, db *gorm.DB) []idxRow {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name, NON_UNIQUE AS non_unique
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'vod'
ORDER BY INDEX_NAME, SEQ_IN_INDEX`).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.STATISTICS: %v", err)
	}
	return rows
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

// uniqueIndexNames returns the set of UNIQUE indexes (NON_UNIQUE=0), which for
// the vod main table must be exactly {PRIMARY} (no user-declared unique key).
func uniqueIndexNames(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	rows := allIndexRows(t, db)
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if r.NonUnique == 0 && !seen[r.IndexName] {
			seen[r.IndexName] = true
			out = append(out, r.IndexName)
		}
	}
	sort.Strings(out)
	return out
}

// TestEmptyDBApplyReplayAndShape is the D02 vod main-table schema acceptance: on
// an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the vod table, a second Up (and a fresh Service
// — the restart equivalent) applies nothing and does not drift the schema
// fingerprint, and the final v11 shape holds against the live
// information_schema metadata (exact column types / nullability / defaults,
// 69 columns, the 16 non-unique indexes, and no unique key beyond PRIMARY).
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single vod migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("vod") {
		t.Fatal("vod table missing after first Up")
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

	// Exact column count = 69 (v11 vod block has no post-create ALTER).
	var colCount int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'vod'`).Scan(&colCount).Error; err != nil {
		t.Fatalf("count vod columns: %v", err)
	}
	if colCount != 69 {
		t.Fatalf("vod column count = %d, want 69", colCount)
	}

	// Exact v11 column shape from information_schema (representative across all
	// type classes: unsigned int / smallint / mediumint / tinyint, char, varchar,
	// decimal(3,1) unsigned, datetime, json, mediumtext).
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("vod.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("vod.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("vod.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("vod.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("vod.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "int", "", "NO", nil)
	assertColumn("type_id", "smallint", "smallint unsigned", "NO", strPtr("0"))
	assertColumn("name", "varchar", "varchar(255)", "NO", strPtr(""))
	assertColumn("letter", "char", "char(1)", "NO", strPtr(""))
	assertColumn("color", "varchar", "varchar(6)", "NO", strPtr(""))
	assertColumn("pic", "varchar", "varchar(1024)", "NO", strPtr(""))
	assertColumn("pic_screenshot", "json", "", "YES", nil)
	assertColumn("status", "tinyint", "tinyint unsigned", "NO", strPtr("0"))
	assertColumn("total", "mediumint", "mediumint unsigned", "NO", strPtr("0"))
	assertColumn("score", "decimal", "decimal(3,1) unsigned", "NO", strPtr("0.0"))
	assertColumn("year", "smallint", "smallint unsigned", "NO", strPtr("0"))
	assertColumn("published_at", "datetime", "", "YES", nil)
	assertColumn("content", "mediumtext", "", "YES", nil)
	assertColumn("recycled_at", "datetime", "", "YES", nil)
	assertColumn("created_at", "datetime", "", "YES", nil)
	assertColumn("updated_at", "datetime", "", "YES", nil)

	// PK id is auto-increment and the only unique key (PRIMARY); the 16
	// secondary indexes are all non-unique.
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("vod.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}
	if uniq := uniqueIndexNames(t, db); len(uniq) != 1 || uniq[0] != "PRIMARY" {
		t.Fatalf("vod unique indexes (NON_UNIQUE=0) = %v, want [PRIMARY] (no user-declared unique key)", uniq)
	}

	// The 16 non-unique indexes in v11 column order.
	indexWant := []struct {
		name string
		cols []string
	}{
		{"idx_list", []string{"type_id", "status", "updated_at"}},
		{"idx_type1", []string{"type_id_1", "status", "updated_at"}},
		{"idx_level", []string{"level", "status", "updated_at"}},
		{"idx_hits", []string{"status", "hits"}},
		{"idx_hits_day", []string{"status", "hits_day"}},
		{"idx_hits_week", []string{"status", "hits_week"}},
		{"idx_hits_month", []string{"status", "hits_month"}},
		{"idx_score", []string{"status", "score"}},
		{"idx_created", []string{"created_at"}},
		{"idx_published", []string{"status", "published_at"}},
		{"idx_name", []string{"name"}},
		{"idx_en", []string{"en"}},
		{"idx_letter", []string{"letter"}},
		{"idx_filter", []string{"type_id", "year", "area", "lang"}},
		{"idx_recycle", []string{"recycled_at"}},
		{"idx_group", []string{"group_id"}},
	}
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("vod PRIMARY columns = %v, want [id]", got)
	}
	for _, w := range indexWant {
		if got := indexColumns(t, db, w.name); !equalStrings(got, w.cols) {
			t.Errorf("vod index %s columns = %v, want %v", w.name, got, w.cols)
		}
	}
	// Total secondary index count = 16 (no stray or missing index).
	secondary := map[string]bool{}
	for _, r := range allIndexRows(t, db) {
		if r.IndexName != "PRIMARY" {
			secondary[r.IndexName] = true
		}
	}
	if len(secondary) != 16 {
		t.Fatalf("vod secondary index count = %d, want 16 (%v)", len(secondary), indexNames(allIndexRows(t, db)))
	}

	// Positive: two rows may share a name/en (no unique key on them); the
	// recycled_at soft-delete marker and JSON screenshot column are writable.
	if err := db.Exec(`INSERT INTO vod (name, en) VALUES ('测试片', 'probe-en')`).Error; err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (name, en) VALUES ('测试片', 'probe-en')`).Error; err != nil {
		t.Fatalf("second same-name insert (no unique key on name): %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (name, pic_screenshot, recycled_at) VALUES ('回收片', JSON_ARRAY('a.jpg'), NOW())`).Error; err != nil {
		t.Fatalf("soft-delete/json insert: %v", err)
	}
	var n int64
	if err := db.Table("vod").Count(&n).Error; err != nil {
		t.Fatalf("count vod: %v", err)
	}
	if n != 3 {
		t.Fatalf("vod row count = %d, want 3", n)
	}

	// Negative: a NULL name (NOT NULL, no default) is rejected as MySQL 1048.
	nullErr := db.Exec(`INSERT INTO vod (name) VALUES (NULL)`).Error
	if nullErr == nil {
		t.Fatal("INSERT vod with NULL name succeeded, want MySQL 1048 (name is NOT NULL)")
	}
	var myErr *mysql.MySQLError
	if !errors.As(nullErr, &myErr) || myErr.Number != 1048 {
		t.Fatalf("NULL name error = %v, want MySQL 1048", nullErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the vod table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(vodUp[0]).Error; err != nil {
		t.Fatalf("partial create vod: %v", err)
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
	if !db.Migrator().HasTable("vod") {
		t.Fatal("vod table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the vod migration is truly
// reversible through the versionledger: after a successful apply, RollbackLast
// drops the table and removes the version record, and a subsequent Up replays
// the DDL to the identical schema fingerprint (the DROP TABLE IF EXISTS Down is
// exercised for real, not just asserted as a string).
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
	if db.Migrator().HasTable("vod") {
		t.Fatal("vod table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("vod") {
		t.Fatal("vod table missing after re-apply")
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
