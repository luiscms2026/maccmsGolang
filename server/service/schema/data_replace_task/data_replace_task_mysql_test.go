package data_replace_task

import (
	"context"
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
// deliberately reused (not a dedicated DATA_REPLACE_TASK_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and data_replace_task-shape assertions"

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
	name := fmt.Sprintf("mgo_data_replace_task_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior data_replace_task / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS data_replace_task`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D16 data_replace_task schema acceptance: on
// an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the data_replace_task table with all 19 columns
// (no deleted_at), the v11 column types (VARCHAR(64) not VARCHAR(191); INT not
// BIGINT for the counters), and the idx_status / idx_kind_created secondary
// indexes; a second Up applies nothing and does not drift the schema
// fingerprint; a minimal task row inserts cleanly (the NOT NULL counters rely
// on their v11 defaults); and the sibling data_replace_task_row table is NOT
// created by this slice.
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
	if !db.Migrator().HasTable("data_replace_task") {
		t.Fatal("data_replace_task table missing after first Up")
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

	// Column-shape verification: every owned column exists, and no soft-delete.
	cols, err := db.Migrator().ColumnTypes("data_replace_task")
	if err != nil {
		t.Fatalf("ColumnTypes(data_replace_task): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range dataReplaceTaskColumns {
		if !present[col] {
			t.Errorf("data_replace_task missing column %q", col)
		}
	}
	if present["deleted_at"] || present["recycled_at"] {
		t.Errorf("data_replace_task must have no soft-delete column (v11 无软删除)")
	}

	// Column fidelity: the notable v11-alignment facts that the Go consumer's
	// GORM model drifts from must hold in the real DDL:
	//   - table_name / field_name / fingerprint are VARCHAR(64), not VARCHAR(191);
	//   - matched/replaced/skipped_count and created_by are INT (not BIGINT);
	//   - id is BIGINT UNSIGNED; kind/status/match_mode are TINYINT;
	//   - search_value/replace_value/filters/error_message are TEXT.
	for _, name := range []string{"table_name", "field_name", "fingerprint"} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("data_replace_task.%s column missing", name)
		}
		if !strings.EqualFold(ct.DatabaseTypeName(), "varchar") {
			t.Errorf("data_replace_task.%s type = %s, want varchar", name, ct.DatabaseTypeName())
		}
		if l, ok := ct.Length(); !ok || l != 64 {
			t.Errorf("data_replace_task.%s length = %d (ok=%t), want 64", name, l, ok)
		}
	}
	for _, name := range []string{"matched_count", "replaced_count", "skipped_count", "created_by"} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("data_replace_task.%s column missing", name)
		}
		if !strings.EqualFold(ct.DatabaseTypeName(), "int") {
			t.Errorf("data_replace_task.%s type = %s, want int (v11 `integer` unsigned, not BIGINT)", name, ct.DatabaseTypeName())
		}
	}
	if ct, ok := findColumn(cols, "id"); !ok || !strings.EqualFold(ct.DatabaseTypeName(), "bigint") {
		t.Errorf("data_replace_task.id type = %s, want bigint", colTypeName(cols, "id"))
	}
	for _, name := range []string{"kind", "status", "match_mode"} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("data_replace_task.%s column missing", name)
		}
		if !strings.EqualFold(ct.DatabaseTypeName(), "tinyint") {
			t.Errorf("data_replace_task.%s type = %s, want tinyint", name, ct.DatabaseTypeName())
		}
	}
	for _, name := range []string{"search_value", "replace_value", "filters", "error_message"} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("data_replace_task.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), "TEXT") {
			t.Errorf("data_replace_task.%s type = %s, want TEXT", name, ct.DatabaseTypeName())
		}
	}

	// Index verification: idx_status and idx_kind_created are non-unique
	// secondary indexes; there is no UNIQUE key on this table.
	idxs, err := db.Migrator().GetIndexes("data_replace_task")
	if err != nil {
		t.Fatalf("GetIndexes(data_replace_task): %v", err)
	}
	secondary := map[string]bool{}
	primary := map[string]bool{}
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "PRIMARY":
			primary[ix.Name()] = unique
		case "idx_status", "idx_kind_created":
			if unique {
				t.Fatalf("data_replace_task.%s must be a non-unique secondary index", ix.Name())
			}
			secondary[ix.Name()] = true
		}
	}
	for _, want := range []string{"idx_status", "idx_kind_created"} {
		if !secondary[want] {
			t.Fatalf("index %s missing among %v", want, idxs)
		}
	}
	if !primary["PRIMARY"] {
		t.Fatalf("PRIMARY KEY (id) missing among %v", idxs)
	}

	// The sibling data_replace_task_row table is a separate slice; it must not
	// be created here.
	if db.Migrator().HasTable("data_replace_task_row") {
		t.Fatal("data_replace_task_row created by the data_replace_task slice; it belongs to a separate slice")
	}

	// Positive: a minimal task row (only the two NOT NULL text columns) inserts
	// cleanly, and the NOT NULL counters / enums fall back to their v11 defaults
	// (kind=0, status=0, match_mode=0, matched_count=0, fingerprint='').
	if err := db.Exec(
		`INSERT INTO data_replace_task (search_value, replace_value) VALUES (?, ?)`,
		"old.example.com", "new.example.com",
	).Error; err != nil {
		t.Fatalf("minimal insert: %v", err)
	}
	var got struct {
		Kind         int8
		Status       int8
		MatchMode    int8
		Fingerprint  string
		MatchedCount int64
		Filters      *string
	}
	if err := db.Table("data_replace_task").
		Select("kind, status, match_mode, fingerprint, matched_count, filters").
		Where("search_value = ?", "old.example.com").Take(&got).Error; err != nil {
		t.Fatalf("read minimal row: %v", err)
	}
	if got.Kind != 0 || got.Status != 0 || got.MatchMode != 0 || got.Fingerprint != "" || got.MatchedCount != 0 || got.Filters != nil {
		t.Fatalf("data_replace_task defaults drifted: kind=%d status=%d match_mode=%d fingerprint=%q matched_count=%d filters=%v, want 0/0/0/''/0/nil",
			got.Kind, got.Status, got.MatchMode, got.Fingerprint, got.MatchedCount, got.Filters)
	}

	// Positive: the merged filters column accepts a JSON payload, and the
	// fingerprint column accepts a full 64-char sha256 hex.
	hash64 := "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8"
	if err := db.Exec(
		`INSERT INTO data_replace_task
  (search_value, replace_value, filters, fingerprint, matched_count, replaced_count, skipped_count, created_by)
  VALUES (?, ?, ?, ?, 3, 2, 1, 7)`,
		"needle", "haystack", `{"id_min":1,"id_max":10}`, hash64,
	).Error; err != nil {
		t.Fatalf("full-row insert: %v", err)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left data_replace_task created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(dataReplaceTaskUp[0]).Error; err != nil {
		t.Fatalf("partial create data_replace_task: %v", err)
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

func colTypeName(cols []gorm.ColumnType, name string) string {
	if ct, ok := findColumn(cols, name); ok {
		return ct.DatabaseTypeName()
	}
	return "<missing>"
}

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
