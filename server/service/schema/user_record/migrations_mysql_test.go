package user_record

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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column/index metadata assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/access_log's migrations_mysql_test.go).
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
	name := fmt.Sprintf("mgo_user_record_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for user_record, aliased to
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
	NumPrecision *int64
	NumScale     *int64
}

// getCol returns the information_schema.COLUMNS metadata for one user_record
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
  NUMERIC_PRECISION AS num_precision,
  NUMERIC_SCALE AS num_scale
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_record' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("user_record.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for user_record.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
	NonUnique int    `gorm:"column:non_unique"`
}

// indexColumns returns the ordered column list for one user_record index.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name, NON_UNIQUE AS non_unique
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_record'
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
		names := make([]string, 0, len(byName))
		for n := range byName {
			names = append(names, n)
		}
		t.Fatalf("user_record index %s not found among %v", indexName, names)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Seq < got[j].Seq })
	cols := make([]string, 0, len(got))
	for _, r := range got {
		cols = append(cols, r.Column)
	}
	return cols
}

// indexUnique reports whether the named index is declared UNIQUE (NON_UNIQUE=0).
func indexUnique(t *testing.T, db *gorm.DB, indexName string) bool {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, NON_UNIQUE AS non_unique
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_record' AND INDEX_NAME = ?`, indexName).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.STATISTICS for %s: %v", indexName, err)
	}
	if len(rows) == 0 {
		t.Fatalf("user_record index %s not found", indexName)
	}
	return rows[0].NonUnique == 0
}

// TestEmptyDBApplyReplayAndShape is the D08 user_record schema acceptance: on
// an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the user_record table, a second Up (and a
// fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, and the final v11 shape holds against the live
// information_schema metadata (exact column types / nullability / defaults,
// PK id auto-increment, the UNIQUE uk_user_obj key, the two non-unique
// indexes).
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single user_record migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("user_record") {
		t.Fatal("user_record table missing after first Up")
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
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("user_record.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("user_record.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("user_record.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("user_record.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("user_record.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "bigint", "bigint unsigned", "NO", nil)
	assertColumn("user_id", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("mid", "tinyint", "tinyint unsigned", "NO", strPtr("0"))
	assertColumn("type", "tinyint", "tinyint unsigned", "NO", strPtr("1"))
	assertColumn("rid", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("sid", "tinyint", "tinyint unsigned", "NO", strPtr("0"))
	assertColumn("nid", "smallint", "smallint unsigned", "NO", strPtr("0"))
	assertColumn("points", "smallint", "smallint unsigned", "NO", strPtr("0"))
	assertColumn("position", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("duration", "int", "int unsigned", "NO", strPtr("0"))
	assertColumn("touch", "bigint", "bigint unsigned", "NO", strPtr("0"))
	assertColumn("created_at", "datetime", "", "YES", nil)

	// id is the PRIMARY KEY with AUTO_INCREMENT (v11 biginteger identity).
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("user_record.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}

	// All integer columns are unsigned (v11 `signed => false` everywhere).
	for _, name := range []string{"id", "user_id", "mid", "type", "rid", "sid", "nid", "points", "position", "duration", "touch"} {
		if c := getCol(t, db, name); !strings.Contains(strings.ToLower(c.ColType), "unsigned") {
			t.Errorf("user_record.%s COLUMN_TYPE = %q, want unsigned", name, c.ColType)
		}
	}

	// Index fidelity: PRIMARY(id), UNIQUE uk_user_obj(user_id, mid, type, rid,
	// sid, nid), non-unique idx_user_list(user_id, mid, type, created_at) and
	// idx_obj(mid, rid, type).
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("user_record PRIMARY columns = %v, want [id]", got)
	}
	if got := indexColumns(t, db, "uk_user_obj"); !equalStrings(got, []string{"user_id", "mid", "type", "rid", "sid", "nid"}) {
		t.Errorf("user_record uk_user_obj columns = %v, want [user_id mid type rid sid nid]", got)
	}
	if !indexUnique(t, db, "uk_user_obj") {
		t.Error("user_record uk_user_obj must be UNIQUE")
	}
	if got := indexColumns(t, db, "idx_user_list"); !equalStrings(got, []string{"user_id", "mid", "type", "created_at"}) {
		t.Errorf("user_record idx_user_list columns = %v, want [user_id mid type created_at]", got)
	}
	if got := indexColumns(t, db, "idx_obj"); !equalStrings(got, []string{"mid", "rid", "type"}) {
		t.Errorf("user_record idx_obj columns = %v, want [mid rid type]", got)
	}

	// Positive example (the G05 upsert contract): the uk_user_obj unique key
	// plus a single INSERT ... ON DUPLICATE KEY UPDATE folds two writes to the
	// same object key into one row, and touch advances monotonically via
	// GREATEST(VALUES(touch), touch + 1).
	upsert := `INSERT INTO user_record
		(user_id, mid, type, rid, sid, nid, points, position, duration, touch, created_at)
	 VALUES (7, 1, 4, 100, 1, 2, 0, 30, 900, 1, NOW())
	 ON DUPLICATE KEY UPDATE
		created_at = VALUES(created_at),
		touch = GREATEST(VALUES(touch), touch + 1),
		position = VALUES(position),
		duration = VALUES(duration)`
	if err := db.Exec(upsert).Error; err != nil {
		t.Fatalf("positive upsert #1: %v", err)
	}
	if err := db.Exec(upsert).Error; err != nil {
		t.Fatalf("positive upsert #2: %v", err)
	}
	var cnt int64
	if err := db.Table("user_record").Where("user_id = 7").Count(&cnt).Error; err != nil {
		t.Fatalf("count user_record: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("user_record row count for user_id=7 = %d, want 1 (uk_user_obj must fold duplicates)", cnt)
	}
	var touch uint64
	if err := db.Table("user_record").Where("user_id = 7").Select("touch").Scan(&touch).Error; err != nil {
		t.Fatalf("read touch: %v", err)
	}
	if touch != 2 {
		t.Fatalf("touch after two upserts = %d, want 2 (GREATEST(VALUES, touch+1) must advance)", touch)
	}

	// Negative example (the uk_user_obj guard): a raw duplicate INSERT without
	// ON DUPLICATE KEY UPDATE must be rejected by the unique key (1062).
	if err := db.Exec(`INSERT INTO user_record (user_id, mid, type, rid, sid, nid) VALUES (7, 1, 4, 100, 1, 2)`).Error; err == nil {
		t.Fatal("duplicate uk_user_obj insert must fail (unique key), but succeeded")
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the user_record table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(userRecordUp[0]).Error; err != nil {
		t.Fatalf("partial create user_record: %v", err)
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
	if !db.Migrator().HasTable("user_record") {
		t.Fatal("user_record table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the user_record migration
// is truly reversible through the versionledger: after a successful apply,
// RollbackLast drops the table and removes the version record, and a subsequent
// Up replays the DDL to the identical schema fingerprint.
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
	if db.Migrator().HasTable("user_record") {
		t.Fatal("user_record table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("user_record") {
		t.Fatal("user_record table missing after re-apply")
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
