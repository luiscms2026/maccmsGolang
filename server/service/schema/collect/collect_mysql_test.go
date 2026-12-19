package collect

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and unique-key assertions"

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
	name := fmt.Sprintf("mgo_collect_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndUniqueKeys is the D10 schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates all nine tables, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the v11 facts (collect has no URL unique key; merged
// check_* columns and JSON columns are present) hold against the live schema,
// and the unique keys (ext_provider.uk_code, resource_site_check.uk_url_hash,
// cj_history.md5 PK) both exist in the live metadata and are enforced.
func TestEmptyDBApplyReplayAndUniqueKeys(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies all three migrations.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 3 {
		t.Fatalf("first Up applied = %d, want 3", n1)
	}
	for _, tbl := range tableNames {
		if !db.Migrator().HasTable(tbl) {
			t.Fatalf("table %s missing after first Up", tbl)
		}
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

	// Merged-ALTER fidelity: collect carries the 20260914000003 (inrule/uprule/
	// urlrole) and 20260922000401 (check_*) columns, and the JSON columns are
	// nullable.
	collectCols, err := db.Migrator().ColumnTypes("collect")
	if err != nil {
		t.Fatalf("ColumnTypes(collect): %v", err)
	}
	for _, want := range []string{"inrule", "uprule", "urlrole", "check_status", "checked_at", "check_latency_ms", "check_error", "binding", "filter_from", "filter_year"} {
		if _, ok := findColumn(collectCols, want); !ok {
			t.Fatalf("collect.%s column missing (ALTER not merged): %v", want, colNames(collectCols))
		}
	}
	for _, want := range []string{"binding", "filter_from", "filter_year", "inrule", "uprule"} {
		col, _ := findColumn(collectCols, want)
		nullable, _ := col.Nullable()
		if !nullable {
			t.Fatalf("collect.%s not nullable (JSON column must be NULL-able): %+v", want, col)
		}
	}

	// v11 fact: collect has NO URL unique key — only the PRIMARY index may be
	// unique. (The resource center resolves same-URL rows to the latest.)
	collectIdxs, err := db.Migrator().GetIndexes("collect")
	if err != nil {
		t.Fatalf("GetIndexes(collect): %v", err)
	}
	for _, ix := range collectIdxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		if unique && !primary {
			t.Fatalf("collect has an unexpected unique index %s (v11 allows same-URL rows): %+v", ix.Name(), ix)
		}
	}

	// Unique-key verification: each UK / PK exists in the live metadata and is
	// UNIQUE.
	uniqueKeys := map[string]string{
		"ext_provider":        "uk_code",
		"resource_site_check": "uk_url_hash",
	}
	for tbl, uk := range uniqueKeys {
		idxs, err := db.Migrator().GetIndexes(tbl)
		if err != nil {
			t.Fatalf("GetIndexes(%s): %v", tbl, err)
		}
		found := false
		for _, ix := range idxs {
			if ix.Name() == uk {
				unique, _ := ix.Unique()
				if !unique {
					t.Fatalf("%s.%s is not unique: %+v", tbl, uk, ix)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("%s.%s index not found among %v", tbl, uk, idxs)
		}
	}

	// cj_history.md5 must be the PRIMARY KEY (the CJ URL dedupe fingerprint).
	cjHistIdxs, err := db.Migrator().GetIndexes("cj_history")
	if err != nil {
		t.Fatalf("GetIndexes(cj_history): %v", err)
	}
	cjPK := false
	for _, ix := range cjHistIdxs {
		primary, _ := ix.PrimaryKey()
		if primary && len(ix.Columns()) == 1 && strings.EqualFold(ix.Columns()[0], "md5") {
			cjPK = true
		}
	}
	if !cjPK {
		t.Fatalf("cj_history primary key is not md5: %v", cjHistIdxs)
	}

	// Enforce at the DB level: duplicate inserts are rejected as MySQL 1062
	// (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	dupCases := []struct {
		name string
		seed string
		dup  string
	}{
		{"ext_provider uk_code", `INSERT INTO ext_provider (code, name) VALUES ('probe-code', 'n')`, `INSERT INTO ext_provider (code, name) VALUES ('probe-code', 'dup')`},
		{"resource_site_check uk_url_hash", `INSERT INTO resource_site_check (url_hash, url) VALUES ('` + strings.Repeat("a", 64) + `', 'http://x')`, `INSERT INTO resource_site_check (url_hash, url) VALUES ('` + strings.Repeat("a", 64) + `', 'http://y')`},
		{"cj_history md5 PK", `INSERT INTO cj_history (md5) VALUES ('` + strings.Repeat("b", 32) + `')`, `INSERT INTO cj_history (md5) VALUES ('` + strings.Repeat("b", 32) + `')`},
	}
	for _, tc := range dupCases {
		if err := db.Exec(tc.seed).Error; err != nil {
			t.Fatalf("%s seed: %v", tc.name, err)
		}
		dupErr := db.Exec(tc.dup).Error
		if dupErr == nil {
			t.Fatalf("%s: duplicate insert succeeded, want MySQL 1062 (unique key not enforced)", tc.name)
		}
		if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
			t.Fatalf("%s: duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", tc.name, dupErr)
		}
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left the `collect` table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// statements re-run without error and the remaining tables plus all three
// ledger versions are applied, ending in the identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the first statement of the first migration:
	// `collect` exists but no schema_migrations ledger row was recorded.
	if err := db.Exec(collectTableUp[0]).Error; err != nil {
		t.Fatalf("partial create collect: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — collect is not re-created (IF NOT EXISTS)
	// and the remaining tables + ledger rows are applied.
	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 3 {
		t.Fatalf("recovery Up applied = %d, want 3", n)
	}
	for _, tbl := range tableNames {
		if !db.Migrator().HasTable(tbl) {
			t.Fatalf("table %s missing after self-heal", tbl)
		}
	}
	var after int64
	_ = db.Table("schema_migrations").Count(&after)
	if after != 3 {
		t.Fatalf("ledger rows after self-heal = %d, want 3", after)
	}

	// And a final Up is a clean 0-increment (idempotent after recovery).
	if n2, err := svc.Up(ctx, Migrations()); err != nil || n2 != 0 {
		t.Fatalf("post-recovery Up = (%d, %v), want (0, nil)", n2, err)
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
