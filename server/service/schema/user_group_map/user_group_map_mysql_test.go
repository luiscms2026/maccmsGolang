package user_group_map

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
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/stat_flow_day's migrations_mysql_test.go).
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
	name := fmt.Sprintf("mgo_usergroupmap_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for user_group_map, aliased to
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

// getCol returns the information_schema.COLUMNS metadata for one
// user_group_map column, failing the test if the column is absent.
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
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group_map' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("user_group_map.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for user_group_map.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one user_group_map index,
// read from information_schema.STATISTICS (SEQ_IN_INDEX ordering).
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group_map'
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
		t.Fatalf("user_group_map index %s not found among %v", indexName, indexNames(rows))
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

// TestEmptyDBApplyReplayAndShape is the D08 user_group_map schema acceptance: on
// an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the user_group_map table, a second Up (and a
// fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, the final v11 shape holds against the live
// information_schema metadata (exact column types / nullability / defaults /
// widths, the composite PRIMARY KEY (user_id, group_id), the single non-unique
// idx_group, no unique key), and the composite-PK semantics are enforced
// positively (one user may map to many groups; one group may map to many users)
// and negatively (the same (user_id, group_id) pair is rejected by the PK).
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single user_group_map migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("user_group_map") {
		t.Fatal("user_group_map table missing after first Up")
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

	// Exact v11 column shape from information_schema.
	assertColumn := func(name, dataType, colType, nullable, colKey string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("user_group_map.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("user_group_map.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("user_group_map.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if c.ColKey != colKey {
			t.Errorf("user_group_map.%s COLUMN_KEY = %q, want %q", name, c.ColKey, colKey)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("user_group_map.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("user_group_map.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("user_id", "int", "int unsigned", "NO", "PRI", nil)
	assertColumn("group_id", "smallint", "smallint unsigned", "NO", "PRI", nil)
	assertColumn("sort", "smallint", "smallint unsigned", "NO", "", strPtr("0"))

	// No auto-increment anywhere (composite PK, no surrogate id).
	if id := getCol(t, db, "user_id"); strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("user_group_map.user_id must not be AUTO_INCREMENT, got extra=%q", id.Extra)
	}

	// Index fidelity from information_schema.STATISTICS: composite PRIMARY(user_id,
	// group_id) plus the single non-unique idx_group(group_id) — no unique key.
	if got := indexColumns(t, db, "PRIMARY"); !equalStrings(got, []string{"user_id", "group_id"}) {
		t.Errorf("user_group_map PRIMARY columns = %v, want [user_id group_id]", got)
	}
	if got := indexColumns(t, db, "idx_group"); !equalStrings(got, []string{"group_id"}) {
		t.Errorf("user_group_map index idx_group columns = %v, want [group_id]", got)
	}
	var idxs []struct {
		IndexName string `gorm:"column:index_name"`
		NonUnique int    `gorm:"column:non_unique"`
	}
	if err := db.Raw(`SELECT INDEX_NAME AS index_name, NON_UNIQUE AS non_unique
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_group_map'
GROUP BY INDEX_NAME, NON_UNIQUE`).Scan(&idxs).Error; err != nil {
		t.Fatalf("query index uniqueness: %v", err)
	}
	if len(idxs) != 2 { // PRIMARY + idx_group
		t.Fatalf("user_group_map index count = %d, want 2 (PRIMARY + idx_group)", len(idxs))
	}
	for _, ix := range idxs {
		if ix.IndexName == "idx_group" && ix.NonUnique != 1 {
			t.Errorf("user_group_map.idx_group must be NON_UNIQUE, got NON_UNIQUE=%d", ix.NonUnique)
		}
		if ix.IndexName == "PRIMARY" && ix.NonUnique != 0 {
			t.Errorf("user_group_map.PRIMARY must be unique, got NON_UNIQUE=%d", ix.NonUnique)
		}
	}

	// Positive 1: one user maps to many groups (the v10 comma-string split).
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (1, 3, 0)`).Error; err != nil {
		t.Fatalf("insert user 1 -> group 3: %v", err)
	}
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (1, 4, 1)`).Error; err != nil {
		t.Fatalf("insert user 1 -> group 4: %v", err)
	}
	// Positive 2: one group maps to many users (idx_group is non-unique).
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (2, 3, 0)`).Error; err != nil {
		t.Fatalf("insert user 2 -> group 3: %v", err)
	}
	var n int64
	if err := db.Table("user_group_map").Count(&n).Error; err != nil {
		t.Fatalf("count user_group_map: %v", err)
	}
	if n != 3 {
		t.Fatalf("user_group_map row count = %d, want 3", n)
	}

	// Negative 1: the same (user_id, group_id) pair is rejected by the composite
	// primary key (a user cannot be mapped to the same group twice). The
	// TranslateError config maps MySQL 1062 to gorm.ErrDuplicatedKey.
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (1, 3, 0)`).Error; err == nil || !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate (user_id=1, group_id=3) insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", err)
	}
	// Negative 2: user_id is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (NULL, 3, 0)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL user_id insert error = %v, want MySQL 1048 cannot be null", err)
	}
	// Negative 3: group_id is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (1, NULL, 0)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL group_id insert error = %v, want MySQL 1048 cannot be null", err)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the user_group_map table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(userGroupMapUp[0]).Error; err != nil {
		t.Fatalf("partial create user_group_map: %v", err)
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
	if !db.Migrator().HasTable("user_group_map") {
		t.Fatal("user_group_map table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the user_group_map migration
// is truly reversible through the versionledger: after a successful apply,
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
	if db.Migrator().HasTable("user_group_map") {
		t.Fatal("user_group_map table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("user_group_map") {
		t.Fatal("user_group_map table missing after re-apply")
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
