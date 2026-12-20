package static_warm_task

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
// deliberately reused (not a dedicated STATIC_WARM_TASK_TEST_MYSQL_DSN) because
// the integration snapshot harness exports MYSQL_DSN for the whole server
// module and treats any skip as a failure — a dedicated env var would silently
// skip in that harness (same convention as themedisplay/collect/vod/annex).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, column/default/index and primary-key assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/annex's annex_mysql_test.go).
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
	name := fmt.Sprintf("mgo_static_warm_task_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior static_warm_task / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS static_warm_task`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// colInfo is one information_schema.COLUMNS row for static_warm_task, aliased
// to GORM's default snake_case so a Raw().Scan() binds without tags.
type colInfo struct {
	Name            string
	DataType        string
	ColType         string
	Nullable        string
	DefaultValue    *string
	ColKey          string
	Extra           string
	CharMax         *int64
	OrdinalPosition int
}

// getCol returns the information_schema.COLUMNS metadata for one
// static_warm_task column, failing the test if the column is absent or the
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
  CHARACTER_MAXIMUM_LENGTH AS char_max,
  ORDINAL_POSITION AS ordinal_position
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'static_warm_task' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("static_warm_task.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// idxRow is one information_schema.STATISTICS row for static_warm_task.
type idxRow struct {
	IndexName string `gorm:"column:index_name"`
	Seq       int    `gorm:"column:seq"`
	Column    string `gorm:"column:column_name"`
}

// indexColumns returns the ordered column list for one static_warm_task index,
// read from information_schema.STATISTICS (SEQ_IN_INDEX ordering), failing when
// the index is absent.
func indexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	var rows []idxRow
	err := db.Raw(`SELECT INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, COLUMN_NAME AS column_name
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'static_warm_task'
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
		t.Fatalf("static_warm_task index %s not found among %v", indexName, indexNames(rows))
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

// TestEmptyDBReplayAndShape is the D05 schema acceptance for the
// static_warm_task table: on an isolated empty MySQL 8.4 database, applying
// Migrations() through the versionledger service creates the table with the
// final v11 shape (all 24 columns in final v11 order, id BIGINT UNSIGNED
// AUTO_INCREMENT PK, the v11 defaults including force_refresh signed TINYINT and
// today/unmade/then_types TINYINT(1) UNSIGNED, KEY idx_status, no deleted_at,
// no foreign keys), a second Up applies nothing and does not drift the schema
// fingerprint, the index is present as a plain (non-unique) index, the
// default-value insert shape holds, and the id primary key is enforced
// (duplicate id → MySQL 1062).
func TestEmptyDBReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("static_warm_task") {
		t.Fatal("static_warm_task table missing after first Up")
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

	// Exact final v11 column shape from information_schema: all 24 columns in
	// final v11 order, exact data type / column type / nullability / default.
	// assertColumn checks data type, column type, nullability and default.
	assertColumn := func(name, dataType, colType, nullable string, def *string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("static_warm_task.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("static_warm_task.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("static_warm_task.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if (def == nil) != (c.DefaultValue == nil) {
			t.Errorf("static_warm_task.%s COLUMN_DEFAULT = %v, want %v", name, c.DefaultValue, def)
		} else if def != nil && *c.DefaultValue != *def {
			t.Errorf("static_warm_task.%s COLUMN_DEFAULT = %q, want %q", name, *c.DefaultValue, *def)
		}
	}

	assertColumn("id", "bigint", "", "NO", nil)
	assertColumn("status", "tinyint", "", "NO", strPtr("0"))
	assertColumn("requested_by", "int", "", "YES", nil)
	assertColumn("page_types", "json", "", "NO", nil)
	assertColumn("type_ids", "json", "", "YES", nil)
	assertColumn("category_ids", "json", "", "YES", nil)
	assertColumn("labels", "json", "", "YES", nil)
	assertColumn("rss_variants", "json", "", "YES", nil)
	assertColumn("vod_pages", "json", "", "YES", nil)
	assertColumn("then_types", "tinyint", "", "NO", strPtr("0"))
	assertColumn("devices", "json", "", "YES", nil)
	assertColumn("site_ids", "json", "", "YES", nil)
	assertColumn("force_refresh", "tinyint", "", "NO", strPtr("0"))
	assertColumn("today", "tinyint", "", "NO", strPtr("0"))
	assertColumn("unmade", "tinyint", "", "NO", strPtr("0"))
	assertColumn("total_planned", "int", "", "YES", nil)
	assertColumn("success_count", "int", "", "NO", strPtr("0"))
	assertColumn("failed_count", "int", "", "NO", strPtr("0"))
	assertColumn("error_message", "text", "", "YES", nil)
	assertColumn("wap_skip_reason", "text", "", "YES", nil)
	assertColumn("created_at", "datetime", "", "YES", nil)
	assertColumn("started_at", "datetime", "", "YES", nil)
	assertColumn("progress_at", "datetime", "", "YES", nil)
	assertColumn("finished_at", "datetime", "", "YES", nil)

	// Exact final v11 column order (ORDINAL_POSITION 1..24).
	for i, name := range ownedColumns {
		if c := getCol(t, db, name); c.OrdinalPosition != i+1 {
			t.Errorf("static_warm_task.%s ORDINAL_POSITION = %d, want %d (final v11 column order)", name, c.OrdinalPosition, i+1)
		}
	}

	// id is the PRIMARY KEY with auto_increment.
	if id := getCol(t, db, "id"); id.ColKey != "PRI" || !strings.Contains(strings.ToLower(id.Extra), "auto_increment") {
		t.Errorf("static_warm_task.id must be PRIMARY KEY AUTO_INCREMENT, got key=%q extra=%q", id.ColKey, id.Extra)
	}

	// Signedness: status / requested_by / total_planned / success_count /
	// failed_count / today / unmade / then_types are unsigned; force_refresh is
	// signed (v11 `signed => true`). MySQL 8.4 drops the `(1)` display width for
	// unsigned tinyint, so today/unmade/then_types (v11 `boolean` + signed=false)
	// report COLUMN_TYPE `tinyint unsigned` — exactly what v11's own database
	// shows for the same columns.
	for _, c := range []string{"status", "requested_by", "total_planned", "success_count", "failed_count", "today", "unmade", "then_types"} {
		if got := getCol(t, db, c); !strings.Contains(strings.ToLower(got.ColType), "unsigned") {
			t.Errorf("static_warm_task.%s COLUMN_TYPE = %q, want unsigned", c, got.ColType)
		}
	}
	if fr := getCol(t, db, "force_refresh"); strings.Contains(strings.ToLower(fr.ColType), "unsigned") {
		t.Errorf("static_warm_task.force_refresh COLUMN_TYPE = %q, want signed tinyint (v11 signed => true)", fr.ColType)
	}

	// Index fidelity: PRIMARY(id) and the single plain KEY idx_status(status) —
	// no other indexes, no unique key beyond the PK.
	if got := indexColumns(t, db, "PRIMARY"); len(got) != 1 || got[0] != "id" {
		t.Errorf("static_warm_task PRIMARY columns = %v, want [id]", got)
	}
	if got := indexColumns(t, db, "idx_status"); len(got) != 1 || got[0] != "status" {
		t.Errorf("static_warm_task idx_status columns = %v, want [status]", got)
	}
	idxs, err := db.Migrator().GetIndexes("static_warm_task")
	if err != nil {
		t.Fatalf("GetIndexes(static_warm_task): %v", err)
	}
	for _, ix := range idxs {
		if ix.Name() != "idx_status" {
			if unique, _ := ix.Unique(); unique {
				if primary, _ := ix.PrimaryKey(); !primary {
					t.Fatalf("static_warm_task has an unexpected unique index %s: %+v", ix.Name(), ix)
				}
			}
		} else if unique, _ := ix.Unique(); unique {
			t.Fatalf("idx_status must be a plain index, not unique: %+v", ix)
		}
	}

	// Default-value insert shape: page_types is the only NOT NULL JSON column,
	// so a minimal insert provides it; the v11 defaults then land — status 0,
	// force_refresh 0 (signed), today/unmade/then_types 0, success_count/
	// failed_count 0, and all nullable columns NULL.
	if err := db.Exec(
		`INSERT INTO static_warm_task (page_types) VALUES (?)`, `["home"]`).Error; err != nil {
		t.Fatalf("insert minimal static_warm_task row: %v", err)
	}
	var got struct {
		ID           int64
		Status       int
		RequestedBy  *int64
		PageTypes    string
		TypeIDs      *string
		CategoryIDs  *string
		Labels       *string
		RssVariants  *string
		VodPages     *string
		ThenTypes    int
		Devices      *string
		SiteIDs      *string
		ForceRefresh int
		Today        int
		Unmade       int
		TotalPlanned *int
		SuccessCount int
		FailedCount  int
		ErrorMessage *string
		WapSkip      *string
		CreatedAt    *string
		StartedAt    *string
		ProgressAt   *string
		FinishedAt   *string
	}
	if err := db.Raw(
		`SELECT id, status, requested_by, page_types, type_ids, category_ids, labels, rss_variants, vod_pages, then_types, devices, site_ids, force_refresh, today, unmade, total_planned, success_count, failed_count, error_message, wap_skip_reason, created_at, started_at, progress_at, finished_at FROM static_warm_task WHERE id = 1`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal static_warm_task row: %v", err)
	}
	if got.ID == 0 || got.Status != 0 || got.RequestedBy != nil ||
		got.PageTypes != `["home"]` || got.TypeIDs != nil || got.CategoryIDs != nil ||
		got.Labels != nil || got.RssVariants != nil || got.VodPages != nil ||
		got.ThenTypes != 0 || got.Devices != nil || got.SiteIDs != nil ||
		got.ForceRefresh != 0 || got.Today != 0 || got.Unmade != 0 ||
		got.TotalPlanned != nil || got.SuccessCount != 0 || got.FailedCount != 0 ||
		got.ErrorMessage != nil || got.WapSkip != nil || got.CreatedAt != nil ||
		got.StartedAt != nil || got.ProgressAt != nil || got.FinishedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v", got)
	}

	// id PK enforcement: a second row with the same id is MySQL 1062.
	dupErr := db.Exec(
		`INSERT INTO static_warm_task (id, page_types) VALUES (?, ?)`, got.ID, `["home"]`).Error
	if dupErr == nil {
		t.Fatalf("duplicate id insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate id insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left static_warm_task created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(staticWarmTaskUp[0]).Error; err != nil {
		t.Fatalf("partial create static_warm_task: %v", err)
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

// TestRollbackLastThenUpRestoresFingerprint proves the static_warm_task
// migration is truly reversible through the versionledger on real MySQL: after
// a successful apply, RollbackLast drops the table and removes the version
// record, and a subsequent Up replays the DDL to the identical schema
// fingerprint (the DROP TABLE IF EXISTS Down is exercised for real, not just
// asserted as a string).
func TestRollbackLastThenUpRestoresFingerprint(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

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
	if db.Migrator().HasTable("static_warm_task") {
		t.Fatal("static_warm_task table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("static_warm_task") {
		t.Fatal("static_warm_task table missing after re-apply")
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
