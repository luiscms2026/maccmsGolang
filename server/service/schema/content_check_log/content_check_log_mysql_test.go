package contentchecklog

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
// deliberately reused (not a dedicated CONTENT_CHECK_LOG_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column/index shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/content_check_run, themedisplay and collect).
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
	name := fmt.Sprintf("mgo_ccl_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndColumnShape is the D02 content_check_log schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates content_check_log, a second Up
// (and a fresh Service — the restart equivalent) applies nothing and does not
// drift the schema fingerprint, the v11 column shape (8 columns, exact types,
// no soft-delete column) holds against the live schema, the three ordinary
// idx_* indexes are present and non-unique, a full row (including a summary
// row with content_id=0) inserts cleanly, the log-only module values
// (actor/role/website) are accepted, a missing created_at is rejected
// (DATETIME NOT NULL), and RollbackLast drops the table so a subsequent Up
// replays it.
func TestEmptyDBApplyReplayAndColumnShape(t *testing.T) {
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
	if !db.Migrator().HasTable("content_check_log") {
		t.Fatal("content_check_log table missing after first Up")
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
		t.Fatalf("second Up applied = %d, want 0 (幂等)", n2)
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

	// Ledger consistency: exactly one version row, with the right version.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// v11 column-shape fidelity: all 8 columns present, no soft-delete column.
	cols, err := db.Migrator().ColumnTypes("content_check_log")
	if err != nil {
		t.Fatalf("ColumnTypes(content_check_log): %v", err)
	}
	for _, want := range []string{
		"id", "created_at", "module", "content_id", "name", "kind", "result", "msg",
	} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("content_check_log.%s column missing: %v", want, colNames(cols))
		}
	}
	if _, ok := findColumn(cols, "deleted_at"); ok {
		t.Fatalf("content_check_log unexpectedly has a deleted_at column (append-only log): %v", colNames(cols))
	}
	if _, ok := findColumn(cols, "recycled_at"); ok {
		t.Fatalf("content_check_log unexpectedly has a recycled_at column (append-only log): %v", colNames(cols))
	}

	// Exact type/width fidelity on the discriminating columns.
	typeAssert := map[string]struct {
		dbType string
		length int64
		hasLen bool
	}{
		"id":         {dbType: "bigint"},
		"created_at": {dbType: "datetime"},
		"module":     {dbType: "varchar", length: 16, hasLen: true},
		"content_id": {dbType: "int"},
		"name":       {dbType: "varchar", length: 255, hasLen: true},
		"kind":       {dbType: "varchar", length: 32, hasLen: true},
		"result":     {dbType: "varchar", length: 16, hasLen: true},
		"msg":        {dbType: "varchar", length: 500, hasLen: true},
	}
	for col, want := range typeAssert {
		ct, ok := findColumn(cols, col)
		if !ok {
			t.Fatalf("content_check_log.%s missing for type assertion", col)
		}
		if got := strings.ToLower(ct.DatabaseTypeName()); got != want.dbType {
			t.Errorf("content_check_log.%s type = %q, want %q", col, got, want.dbType)
		}
		if want.hasLen {
			gotLen, ok := ct.Length()
			if !ok {
				t.Errorf("content_check_log.%s length unavailable", col)
			} else if gotLen != want.length {
				t.Errorf("content_check_log.%s length = %d, want %d", col, gotLen, want.length)
			}
		}
	}

	// Index verification: all three v11 indexes present and ordinary (NOT
	// unique) — v11 declares no unique key on this append-only table.
	idxs, err := db.Migrator().GetIndexes("content_check_log")
	if err != nil {
		t.Fatalf("GetIndexes(content_check_log): %v", err)
	}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if u, _ := ix.Unique(); !u {
			ordinary[ix.Name()] = true
		}
	}
	for _, want := range []string{"idx_created_at", "idx_module_content", "idx_kind_created"} {
		if !ordinary[want] {
			t.Fatalf("index %s missing or unexpectedly unique among indexes: %v", want, idxs)
		}
	}

	// Positive: a full fail row (all NOT NULL columns supplied) inserts cleanly.
	insert := `INSERT INTO content_check_log (created_at, module, content_id, name, kind, result, msg) VALUES (?, ?, ?, ?, ?, ?, ?)`
	if err := db.Exec(insert, "2026-12-20 00:00:00", "vod", 42, "测试片", "fail", "fail", "line1: timeout").Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}

	// Positive: a summary row carries content_id=0 and name='' (v11
	// ContentCheckRunService writes summary with contentId=0, name='').
	if err := db.Exec(insert, "2026-12-20 00:00:01", "vod", 0, "", "summary", "ok", "checked=100 fail=1").Error; err != nil {
		t.Fatalf("summary insert: %v", err)
	}

	// Positive: the log-only module values actor/role/website (no check_*
	// columns) are accepted by the plain VARCHAR(16) column.
	for _, mod := range []string{"actor", "role", "website"} {
		if err := db.Exec(insert, "2026-12-20 00:00:02", mod, 7, "快照名", "fail", "fail", "pic unreachable").Error; err != nil {
			t.Fatalf("log-only module %q insert: %v", mod, err)
		}
	}

	// Positive: duplicate rows are recordable (no unique key) — append-only.
	if err := db.Exec(insert, "2026-12-20 00:00:03", "vod", 42, "测试片", "fail", "fail", "line1: timeout").Error; err != nil {
		t.Fatalf("duplicate-row insert (append-only, no unique key): %v", err)
	}

	// Negative: created_at is DATETIME NOT NULL with no default — an insert
	// that omits it is rejected by MySQL.
	noCreatedAt := `INSERT INTO content_check_log (module, content_id, name, kind, result, msg) VALUES (?, ?, ?, ?, ?, ?)`
	if err := db.Exec(noCreatedAt, "vod", 1, "x", "fail", "fail", "x").Error; err == nil {
		t.Fatal("insert without created_at succeeded, want MySQL NOT NULL rejection")
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("content_check_log") {
		t.Fatal("content_check_log table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("content_check_log") {
		t.Fatal("content_check_log table not recreated after rollback + Up")
	}
	fp4, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp4 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp4)
	}
}

func colNames(cols []gorm.ColumnType) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name())
	}
	return out
}

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
