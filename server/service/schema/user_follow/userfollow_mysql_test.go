package userfollow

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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and composite-PK/index metadata assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/collect's collect_mysql_test.go and access_log's
// migrations_mysql_test.go).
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
	name := fmt.Sprintf("mgo_userfollow_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for user_follow, aliased to
// GORM's default snake_case so a Raw().Scan() binds without tags.
type colInfo struct {
	Name         string
	DataType     string
	ColType      string
	Nullable     string
	DefaultValue *string
	ColKey       string
	Extra        string
}

// getCol returns the information_schema.COLUMNS metadata for one user_follow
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
  EXTRA AS extra
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_follow' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("user_follow.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for user_follow.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one user_follow index, read
// from information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing when the
// index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_follow'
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
		t.Fatalf("user_follow index %s not found among %v", indexName, indexNames(rows))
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

// TestEmptyDBApplyReplayAndShape is the D11 user_follow schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the user_follow table, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the final v11 shape holds against the live
// information_schema metadata (exact unsigned column types / nullability /
// defaults, composite PK, two non-unique indexes in v11 column order), and the
// composite-PK uniqueness is enforced positively (duplicate (user_id,
// follow_uid) rejected) plus the NOT NULL and default semantics are exercised.
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single user_follow migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("user_follow") {
		t.Fatal("user_follow table missing after first Up")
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
			t.Errorf("user_follow.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("user_follow.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("user_follow.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("user_follow.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("user_follow.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("user_id", "int", "int unsigned", "NO", nil)
	assertColumn("follow_uid", "int", "int unsigned", "NO", nil)
	assertColumn("status", "tinyint", "tinyint unsigned", "NO", strPtr("1"))
	assertColumn("mutual", "tinyint", "tinyint unsigned", "NO", strPtr("0"))
	assertColumn("created_at", "datetime", "", "YES", nil)

	// No surrogate id column may exist (v10 follow_id dropped): a direct
	// information_schema probe must return zero rows for COLUMN_NAME='id'.
	var idCols []colInfo
	if err := db.Raw(`SELECT COLUMN_NAME AS name FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_follow' AND COLUMN_NAME = 'id'`).Scan(&idCols).Error; err != nil {
		t.Fatalf("probe user_follow.id: %v", err)
	}
	if len(idCols) != 0 {
		t.Errorf("user_follow must not have a surrogate id column, found %d id row(s)", len(idCols))
	}

	// Index fidelity from information_schema.STATISTICS: PRIMARY(user_id,
	// follow_uid) plus the two non-unique v11 indexes in exact column order.
	if got := indexColumns(t, db, "PRIMARY"); !equalStrings(got, []string{"user_id", "follow_uid"}) {
		t.Errorf("user_follow PRIMARY columns = %v, want [user_id follow_uid]", got)
	}
	for _, w := range []struct {
		name string
		cols []string
	}{
		{"idx_follow_uid", []string{"follow_uid", "status"}},
		{"idx_created", []string{"created_at"}},
	} {
		if got := indexColumns(t, db, w.name); !equalStrings(got, w.cols) {
			t.Errorf("user_follow index %s columns = %v, want %v", w.name, got, w.cols)
		}
	}

	// Positive 1: a normal follow row inserts cleanly with the v11 defaults
	// (status=1 正常, mutual=0 非互关) applied.
	if err := db.Exec(`INSERT INTO user_follow (user_id, follow_uid) VALUES (1, 2)`).Error; err != nil {
		t.Fatalf("positive default insert: %v", err)
	}
	// Positive 2: an explicit status=0 (已取消) + mutual=1 (互关) row, exercising
	// both flags and the created_at column (mirrors the mutual double-entry that
	// follow/store.go writes for TestD11/G02).
	if err := db.Exec(`INSERT INTO user_follow (user_id, follow_uid, status, mutual, created_at) VALUES (2, 1, 1, 1, NOW())`).Error; err != nil {
		t.Fatalf("positive explicit insert: %v", err)
	}
	if err := db.Exec(`INSERT INTO user_follow (user_id, follow_uid, status, mutual, created_at) VALUES (3, 1, 0, 0, NOW())`).Error; err != nil {
		t.Fatalf("positive cancelled insert: %v", err)
	}
	var n int64
	if err := db.Table("user_follow").Count(&n).Error; err != nil {
		t.Fatalf("count user_follow: %v", err)
	}
	if n != 3 {
		t.Fatalf("user_follow row count = %d, want 3", n)
	}

	// Negative 1: the composite PK must reject a duplicate (user_id, follow_uid)
	// pair (MySQL 1062 duplicate entry, surfaced by GORM TranslateError as
	// gorm.ErrDuplicatedKey) — one row per follower/followee.
	err = db.Exec(`INSERT INTO user_follow (user_id, follow_uid) VALUES (1, 2)`).Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate (1,2) insert error = %v, want gorm.ErrDuplicatedKey", err)
	}

	// Negative 2: user_id is NOT NULL — an explicit NULL must be rejected.
	// MySQL 1048 is not in GORM's TranslateError table, so it surfaces as the
	// raw "Column 'user_id' cannot be null" message.
	err = db.Exec(`INSERT INTO user_follow (user_id, follow_uid) VALUES (NULL, 9)`).Error
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cannot be null") {
		t.Fatalf("NULL user_id insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Rollback + re-apply: RollbackLast drops the table and its version record;
	// a subsequent Up replays the identical schema fingerprint.
	m, err := svc.RollbackLast(ctx, Migrations())
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if m.Version != Version {
		t.Fatalf("RollbackLast version = %d, want %d", m.Version, Version)
	}
	if db.Migrator().HasTable("user_follow") {
		t.Fatal("user_follow table still present after RollbackLast (Down must drop it)")
	}
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("user_follow") {
		t.Fatal("user_follow table missing after re-apply")
	}
	fpAfter, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-apply: %v", err)
	}
	if fpBefore := fp1; fpBefore != fpAfter {
		t.Fatalf("rollback + re-apply drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fpBefore, fpAfter)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the user_follow table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(userFollowUp[0]).Error; err != nil {
		t.Fatalf("partial create user_follow: %v", err)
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
	if !db.Migrator().HasTable("user_follow") {
		t.Fatal("user_follow table missing after self-heal")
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
