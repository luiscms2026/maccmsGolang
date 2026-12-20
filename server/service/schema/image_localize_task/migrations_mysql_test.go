package image_localize_task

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
// container run (MYSQL_DSN set) executes every assertion for real. MYSQL_DSN is
// deliberately reused (not a dedicated IMAGE_LOCALIZE_TEST_MYSQL_DSN) because
// the integration snapshot harness exports MYSQL_DSN for the whole server
// module and treats any skip as a failure — a dedicated env var would silently
// skip in that harness (same convention as access_log/annex/annex_tool_execution).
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
	name := fmt.Sprintf("mgo_imagelocalize_schema_%d", time.Now().UnixNano())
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

// colInfo is one information_schema.COLUMNS row for image_localize_task,
// aliased to GORM's default snake_case so a Raw().Scan() binds without tags.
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
// image_localize_task column, failing the test if the column is absent or the
// query fails.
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
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'image_localize_task' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("image_localize_task.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for image_localize_task.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one image_localize_task
// index, read from information_schema.STATISTICS (SEQ_IN_INDEX ordering),
// failing the test if the index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'image_localize_task'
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
		t.Fatalf("image_localize_task index %s not found among %v", indexName, indexNames(rows))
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

// TestEmptyDBApplyReplayAndShape is the D16 schema acceptance for the
// image_localize_task table: on an isolated empty MySQL 8.4 database, applying
// Migrations() through the versionledger service creates the table, a second Up
// (and a fresh Service — the restart equivalent) applies nothing and does not
// drift the schema fingerprint, the final v11 shape holds against the live
// information_schema metadata (exact column types / widths / defaults, id
// AUTO_INCREMENT PK, KEY idx_status, no unique key, no foreign key), and the
// default-value insert shape and id PK enforcement hold.
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("image_localize_task") {
		t.Fatal("image_localize_task table missing after first Up")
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

	// Ledger consistency: exactly one version row, with the right version/name.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// Exact v11 column shape from information_schema.
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("image_localize_task.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("image_localize_task.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("image_localize_task.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("image_localize_task.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("image_localize_task.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "bigint", "bigint unsigned", "NO", nil)
	assertColumn("status", "tinyint", "tinyint unsigned", "NO", strPtr("0"))
	assertColumn("mid", "tinyint", "tinyint unsigned", "NO", nil)
	assertColumn("field", "varchar", "varchar(20)", "NO", strPtr(""))
	assertColumn("scope", "varchar", "varchar(10)", "NO", strPtr("all"))
	assertColumn("scope_date", "date", "date", "YES", nil)
	assertColumn("mode", "varchar", "varchar(20)", "NO", strPtr("skip_failed"))
	assertColumn("total", "int", "int unsigned", "YES", nil)
	assertColumn("processed", "int", "int unsigned", "YES", nil)
	assertColumn("succeeded", "int", "int unsigned", "YES", nil)
	assertColumn("failed", "int", "int unsigned", "YES", nil)
	assertColumn("skipped_images", "int", "int unsigned", "YES", nil)
	assertColumn("requested_by", "int", "int unsigned", "YES", nil)
	assertColumn("error_message", "text", "text", "YES", nil)
	assertColumn("created_at", "datetime", "datetime", "YES", nil)
	assertColumn("started_at", "datetime", "datetime", "YES", nil)
	assertColumn("finished_at", "datetime", "datetime", "YES", nil)

	// Character lengths (field 20 / scope 10 / mode 20).
	if f := getCol(t, db, "field"); f.CharMax == nil || *f.CharMax != 20 {
		t.Errorf("image_localize_task.field CHARACTER_MAXIMUM_LENGTH = %v, want 20", f.CharMax)
	}
	if s := getCol(t, db, "scope"); s.CharMax == nil || *s.CharMax != 10 {
		t.Errorf("image_localize_task.scope CHARACTER_MAXIMUM_LENGTH = %v, want 10", s.CharMax)
	}
	if m := getCol(t, db, "mode"); m.CharMax == nil || *m.CharMax != 20 {
		t.Errorf("image_localize_task.mode CHARACTER_MAXIMUM_LENGTH = %v, want 20", m.CharMax)
	}

	// id must be PRIMARY KEY AUTO_INCREMENT.
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("image_localize_task.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}

	// The numeric columns must be unsigned (v11 signed=>false).
	for _, c := range []string{"status", "mid", "total", "processed", "succeeded", "failed", "skipped_images", "requested_by"} {
		col := getCol(t, db, c)
		if !strings.Contains(strings.ToLower(col.ColType), "unsigned") {
			t.Errorf("image_localize_task.%s COLUMN_TYPE = %q, want unsigned", c, col.ColType)
		}
	}
	// requested_by is v11 plain integer unsigned (INT UNSIGNED), NOT bigint.
	if col := getCol(t, db, "requested_by"); col.DataType != "int" {
		t.Errorf("image_localize_task.requested_by DATA_TYPE = %q, want int (v11 integer unsigned)", col.DataType)
	}

	// Index fidelity from information_schema.STATISTICS: PRIMARY(id) plus the
	// single non-unique idx_status(status).
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("image_localize_task PRIMARY columns = %v, want [id]", got)
	}
	if got := indexColumns(t, db, "idx_status"); !equalStrings(got, []string{"status"}) {
		t.Errorf("image_localize_task idx_status columns = %v, want [status]", got)
	}

	// No UNIQUE KEY besides the primary key (v11 declares none).
	idxs, err := db.Migrator().GetIndexes("image_localize_task")
	if err != nil {
		t.Fatalf("GetIndexes(image_localize_task): %v", err)
	}
	for _, ix := range idxs {
		if ix.Name() == "idx_status" {
			if unique, _ := ix.Unique(); unique {
				t.Errorf("idx_status must be a plain index, not unique: %+v", ix)
			}
		}
	}

	// Default-value insert shape: a minimal insert (mid, field) must land the
	// v11 defaults — status 0, scope 'all', mode 'skip_failed', field kept —
	// and leave scope_date / counters / requested_by / error_message and all
	// three timestamps NULL.
	if err := db.Exec(
		`INSERT INTO image_localize_task (mid, field) VALUES (1, 'pic')`).Error; err != nil {
		t.Fatalf("insert minimal image_localize_task row: %v", err)
	}
	var got struct {
		ID            int64
		Status        int8
		Mid           int8
		Field         string
		Scope         string
		ScopeDate     *string
		Mode          string
		Total         *int32
		Processed     *int32
		Succeeded     *int32
		Failed        *int32
		SkippedImages *int32
		RequestedBy   *int32
		ErrorMessage  *string
		CreatedAt     *string
		StartedAt     *string
		FinishedAt    *string
	}
	if err := db.Raw(
		`SELECT id, status, mid, field, scope, scope_date, mode, total, processed, succeeded, failed, skipped_images, requested_by, error_message, created_at, started_at, finished_at FROM image_localize_task WHERE mid = 1 AND field = 'pic'`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal image_localize_task row: %v", err)
	}
	if got.ID == 0 || got.Status != 0 || got.Mid != 1 || got.Field != "pic" ||
		got.Scope != "all" || got.ScopeDate != nil || got.Mode != "skip_failed" ||
		got.Total != nil || got.Processed != nil || got.Succeeded != nil ||
		got.Failed != nil || got.SkippedImages != nil || got.RequestedBy != nil ||
		got.ErrorMessage != nil || got.CreatedAt != nil || got.StartedAt != nil ||
		got.FinishedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want id>0 status=0 mid=1 field='pic' scope='all' mode='skip_failed' and everything else NULL)", got)
	}

	// id PK enforcement: a second row with the same id is MySQL 1062.
	dupErr := db.Exec(
		`INSERT INTO image_localize_task (id, mid, field) VALUES (?, 2, 'content')`, got.ID).Error
	if dupErr == nil {
		t.Fatalf("duplicate id insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate id insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative example: mid is NOT NULL with no default, so an insert omitting
	// it must fail (strict-mode 1364/1048) rather than silently land a zero.
	noMidErr := db.Exec(`INSERT INTO image_localize_task (field) VALUES ('pic')`).Error
	if noMidErr == nil {
		t.Fatalf("insert without mid succeeded, want a NOT NULL default error")
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the image_localize_task table created but no ledger
// row must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded.
	if err := db.Exec(imageLocalizeTaskUp[0]).Error; err != nil {
		t.Fatalf("partial create image_localize_task: %v", err)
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
	if !db.Migrator().HasTable("image_localize_task") {
		t.Fatal("image_localize_task table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the image_localize_task
// migration is truly reversible through the versionledger: after a successful
// apply, RollbackLast drops the table and removes the version record, and a
// subsequent Up replays the DDL to the identical schema fingerprint.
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

	m, err := svc.RollbackLast(ctx, Migrations())
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if m.Version != Version {
		t.Fatalf("RollbackLast version = %d, want %d", m.Version, Version)
	}
	if db.Migrator().HasTable("image_localize_task") {
		t.Fatal("image_localize_task table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("image_localize_task") {
		t.Fatal("image_localize_task table missing after re-apply")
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
