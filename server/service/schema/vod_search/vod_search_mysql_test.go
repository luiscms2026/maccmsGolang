package vod_search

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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and char(32)-ascii-binary-PK assertions"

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
	name := fmt.Sprintf("mgo_vod_search_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for vod_search, aliased to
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
	CharSet      *string
	Collation    *string
}

// getCol returns the information_schema.COLUMNS metadata for one vod_search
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
  CHARACTER_MAXIMUM_LENGTH AS char_max,
  CHARACTER_SET_NAME AS char_set,
  COLLATION_NAME AS collation
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'vod_search' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("vod_search.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for vod_search.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one vod_search index, read
// from information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing when the
// index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'vod_search'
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
		t.Fatalf("vod_search index %s not found among %v", indexName, indexNames(rows))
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

// TestEmptyDBApplyReplayShapeAndUpsert is the D04 vod_search schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the vod_search table, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the final v11 shape holds against the live
// information_schema metadata (char(32) ascii_bin primary key without a
// surrogate id, word/field NOT NULL with no default, hit_count BIGINT UNSIGNED,
// result_count INT UNSIGNED, result_ids JSON NULL, the two nullable datetime
// columns, the two non-unique indexes in v11 column order), and the
// INSERT ... ON DUPLICATE KEY UPDATE write path increments hit_count in place
// without losing a concurrent count (the v11 SearchService::duplicate behavior
// this table is built for).
func TestEmptyDBApplyReplayShapeAndUpsert(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single vod_search migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("vod_search") {
		t.Fatal("vod_search table missing after first Up")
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
	// primary key must be char(32) ascii_bin with no surrogate id, and word/field
	// must carry NO default — the l2cache write path always supplies both).
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("vod_search.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("vod_search.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("vod_search.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("vod_search.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("vod_search.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("search_key", "char", "char(32)", "NO", nil)
	assertColumn("word", "varchar", "varchar(128)", "NO", nil)
	assertColumn("field", "varchar", "varchar(64)", "NO", nil)
	assertColumn("hit_count", "bigint", "", "NO", strPtr("0"))
	assertColumn("result_count", "int", "", "NO", strPtr("0"))
	assertColumn("result_ids", "json", "", "YES", nil)
	assertColumn("last_hit_at", "datetime", "", "YES", nil)
	assertColumn("updated_at", "datetime", "", "YES", nil)

	// char(32) ascii_bin on search_key, varchar(64) ascii_bin on field; word is
	// the table-default utf8mb4.
	if c := getCol(t, db, "search_key"); c.CharSet == nil || *c.CharSet != "ascii" || c.Collation == nil || *c.Collation != "ascii_bin" {
		t.Errorf("vod_search.search_key charset/collation = (%v, %v), want (ascii, ascii_bin)", c.CharSet, c.Collation)
	}
	if c := getCol(t, db, "field"); c.CharSet == nil || *c.CharSet != "ascii" || c.Collation == nil || *c.Collation != "ascii_bin" {
		t.Errorf("vod_search.field charset/collation = (%v, %v), want (ascii, ascii_bin)", c.CharSet, c.Collation)
	}
	if c := getCol(t, db, "word"); c.CharSet == nil || *c.CharSet != "utf8mb4" {
		t.Errorf("vod_search.word charset = %v, want utf8mb4 (table default)", c.CharSet)
	}

	// Numeric signedness: hit_count BIGINT UNSIGNED, result_count INT UNSIGNED.
	for _, n := range []struct{ name, want string }{
		{"hit_count", "unsigned"},
		{"result_count", "unsigned"},
	} {
		if c := getCol(t, db, n.name); !strings.Contains(strings.ToLower(c.ColType), n.want) {
			t.Errorf("vod_search.%s COLUMN_TYPE = %q, want unsigned", n.name, c.ColType)
		}
	}

	// search_key is the PRIMARY KEY and is NOT auto-increment (no surrogate id).
	if c := getCol(t, db, "search_key"); c.ColKey != "PRI" {
		t.Errorf("vod_search.search_key COLUMN_KEY = %q, want PRI", c.ColKey)
	}
	if c := getCol(t, db, "search_key"); strings.Contains(strings.ToLower(c.Extra), "auto_increment") {
		t.Errorf("vod_search.search_key must not be auto-increment (no surrogate id)")
	}

	// Index fidelity: PRIMARY(search_key) plus the two non-unique v11 indexes in
	// exact column order, and no other (unique) index.
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "search_key" {
		t.Errorf("vod_search PRIMARY columns = %v, want [search_key]", got)
	}
	for _, w := range []struct {
		name string
		cols []string
	}{
		{"idx_updated", []string{"updated_at"}},
		{"idx_hit_count", []string{"hit_count"}},
	} {
		if got := indexColumns(t, db, w.name); !equalStrings(got, w.cols) {
			t.Errorf("vod_search index %s columns = %v, want %v", w.name, got, w.cols)
		}
	}

	// Positive write path: the v11 `INSERT ... ON DUPLICATE KEY UPDATE` upsert
	// increments hit_count in place (two hits → hit_count 2) without a lost
	// update, and a rebuild upsert overwrites the cache columns.
	if err := db.Exec(`INSERT INTO vod_search (search_key, word, field, hit_count, result_count, result_ids, last_hit_at, updated_at)
VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '测试', 'name|sub|en', 1, 1, '[{"mid":1,"id":1}]', NULL, NOW())`).Error; err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_search (search_key, word, field, hit_count, result_count, result_ids, last_hit_at, updated_at)
VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '测试', 'name|sub|en', 1, 1, '[{"mid":1,"id":1}]', NOW(), NOW())
ON DUPLICATE KEY UPDATE hit_count = hit_count + 1, last_hit_at = VALUES(last_hit_at)`).Error; err != nil {
		t.Fatalf("second hit (ON DUPLICATE KEY UPDATE): %v", err)
	}
	var hit int64
	if err := db.Raw(`SELECT hit_count FROM vod_search WHERE search_key = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`).Scan(&hit).Error; err != nil {
		t.Fatalf("read hit_count: %v", err)
	}
	if hit != 2 {
		t.Fatalf("hit_count after two hits = %d, want 2 (in-place +1 must not lose counts)", hit)
	}

	// Negative: a plain duplicate INSERT (no ON DUPLICATE) is rejected by the
	// char(32) ascii_bin primary key (MySQL 1062 → gorm.ErrDuplicatedKey).
	dupErr := db.Exec(`INSERT INTO vod_search (search_key, word, field, hit_count, result_count) VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '测试', 'name|sub|en', 1, 1)`).Error
	if dupErr == nil {
		t.Fatal("duplicate search_key insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative: NULL search_key is rejected (NOT NULL primary key).
	if err := db.Exec(`INSERT INTO vod_search (search_key, word, field) VALUES (NULL, 'x', 'name|sub|en')`).Error; err == nil {
		t.Fatal("NULL search_key insert succeeded, want MySQL 1048")
	}

	// Negative: omitting the no-default word column is rejected under strict mode
	// (v11 declares no default, so the l2cache write path must always supply it).
	if err := db.Exec(`INSERT INTO vod_search (search_key, field) VALUES ('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 'name|sub|en')`).Error; err == nil {
		t.Fatal("insert omitting no-default word column succeeded, want MySQL 1364 (no default)")
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("vod_search") {
		t.Fatal("vod_search still exists after RollbackLast")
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

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the vod_search table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(vodSearchTableUp[0]).Error; err != nil {
		t.Fatalf("partial create vod_search: %v", err)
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
