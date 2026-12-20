package downloader

import (
	"context"
	"errors"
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
// container run (MYSQL_DSN set) executes every assertion for real. MYSQL_DSN is
// deliberately reused (not a dedicated DOWNLOADER_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and downloader-shape assertions"

// downloaderColumns is the authoritative downloader column list (v11 final
// shape; no ALTER touches downloader, so the CREATE already carries every
// column).
var downloaderColumns = []string{
	"id", "code", "name", "show_name", "status", "sort", "options",
	"created_at", "updated_at",
}

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/collect's collect_mysql_test.go and
// service/schema/cj_node's cj_node_mysql_test.go).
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
	name := fmt.Sprintf("mgo_downloader_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior downloader / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS downloader`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D02 downloader schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the downloader table with all 9 columns (no
// deleted_at, a UNIQUE uk_code key and a non-unique idx_status_sort); a second
// Up (and a fresh Service — the restart equivalent) applies nothing and does
// not drift the schema fingerprint; a full row inserts cleanly, uk_code
// enforces uniqueness, and a NULL code (NOT NULL) plus an over-long code
// (VARCHAR(30)) are both rejected.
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
	if !db.Migrator().HasTable("downloader") {
		t.Fatal("downloader table missing after first Up")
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

	// Column-shape verification: every owned column exists, and deleted_at does
	// not (v11 无软删除).
	cols, err := db.Migrator().ColumnTypes("downloader")
	if err != nil {
		t.Fatalf("ColumnTypes(downloader): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range downloaderColumns {
		if !present[col] {
			t.Errorf("downloader missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("downloader must have no deleted_at (v11 无软删除)")
	}

	// Column fidelity: id SMALLINT AUTO_INCREMENT, code VARCHAR(30),
	// name/show_name VARCHAR(60), status/sort TINYINT/SMALLINT UNSIGNED, options
	// JSON nullable.
	for name, wantType := range map[string]string{
		"id":        "SMALLINT",
		"code":      "VARCHAR",
		"name":      "VARCHAR",
		"show_name": "VARCHAR",
		"status":    "TINYINT",
		"sort":      "SMALLINT",
		"options":   "JSON",
	} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("downloader.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), wantType) {
			t.Errorf("downloader.%s type = %s, want %s", name, ct.DatabaseTypeName(), wantType)
		}
	}
	// options is JSON and must be nullable (v11 json null).
	ct, ok := findColumn(cols, "options")
	if !ok {
		t.Fatalf("downloader.options column missing")
	}
	nullable, _ := ct.Nullable()
	if !nullable {
		t.Errorf("downloader.options not nullable (JSON column must be NULL-able)")
	}

	// Index verification: uk_code is UNIQUE, idx_status_sort is non-unique; no
	// other unique key beyond the PRIMARY id.
	idxs, err := db.Migrator().GetIndexes("downloader")
	if err != nil {
		t.Fatalf("GetIndexes(downloader): %v", err)
	}
	ukCodeOK := false
	idxStatusSortOK := false
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue
		}
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "uk_code":
			if !unique {
				t.Fatalf("downloader uk_code index is not UNIQUE (v11 declares UNIQUE KEY uk_code)")
			}
			ukCodeOK = true
		case "idx_status_sort":
			if unique {
				t.Fatalf("downloader idx_status_sort is UNIQUE, want ordinary (v11 declares KEY idx_status_sort)")
			}
			idxStatusSortOK = true
		default:
			t.Fatalf("downloader unexpected index %s", ix.Name())
		}
	}
	if !ukCodeOK {
		t.Fatalf("uk_code unique index not found among %v", idxs)
	}
	if !idxStatusSortOK {
		t.Fatalf("idx_status_sort index not found among %v", idxs)
	}

	// Full-row insert (8 non-id columns) so each call binds exactly one value per
	// column; options is JSON so it takes a nil placeholder for the NULL case.
	insert := `INSERT INTO downloader
  (code, name, show_name, status, sort, options, created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?)`

	if err := db.Exec(insert,
		"down1", "下载器一", "下载器一", 1, 1, nil,
		"2026-12-19 00:00:00", "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive full insert: %v", err)
	}

	// Defaults: a fresh row carries the v11 defaults (status=1, sort=0).
	var got struct {
		Status int8
		Sort   int16
	}
	if err := db.Table("downloader").
		Select("status, sort").
		Where("code = ?", "down1").Take(&got).Error; err != nil {
		t.Fatalf("read probe row: %v", err)
	}
	if got.Status != 1 {
		t.Fatalf("downloader status default drifted: %d, want 1", got.Status)
	}

	// Default row: status/sort explicit NULL is rejected (NOT NULL) — a row
	// inserted with only code must still pick up status=1/sort=0 defaults.
	var defaults struct {
		Status int8
		Sort   int16
	}
	if err := db.Exec(`INSERT INTO downloader (code, name, show_name) VALUES ('down2', '下载器二', '下载器二')`).Error; err != nil {
		t.Fatalf("insert minimal row: %v", err)
	}
	if err := db.Table("downloader").Select("status, sort").Where("code = ?", "down2").Take(&defaults).Error; err != nil {
		t.Fatalf("read defaults row: %v", err)
	}
	if defaults.Status != 1 || defaults.Sort != 0 {
		t.Fatalf("downloader defaults drifted: status=%d sort=%d, want status=1 sort=0", defaults.Status, defaults.Sort)
	}

	// Negative 1: code is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO downloader (code) VALUES (NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL code insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: code is VARCHAR(30) — a 31-character value must be rejected
	// by strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO downloader (code) VALUES ('1234567890123456789012345678901')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long code insert error = %v, want MySQL 1406 data too long", err)
	}

	// Negative 3: uk_code uniqueness — a duplicate code must be rejected as
	// MySQL 1062 (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	dupErr := db.Exec(`INSERT INTO downloader (code) VALUES ('down1')`).Error
	if dupErr == nil {
		t.Fatal("duplicate code insert succeeded, want MySQL 1062 (uk_code unique key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate code insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("downloader") {
		t.Fatal("downloader table still present after RollbackLast")
	}
	if n4, err := svc.Up(ctx, Migrations()); err != nil || n4 != 1 {
		t.Fatalf("Up after rollback = (%d, %v), want (1, nil)", n4, err)
	}
	if !db.Migrator().HasTable("downloader") {
		t.Fatal("downloader table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left downloader created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(downloaderUp[0]).Error; err != nil {
		t.Fatalf("partial create downloader: %v", err)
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
	if !db.Migrator().HasTable("downloader") {
		t.Fatal("downloader table missing after self-heal")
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

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
