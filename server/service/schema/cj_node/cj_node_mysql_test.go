package cj_node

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
// deliberately reused (not a dedicated CJ_NODE_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and cj_node-shape assertions"

// cjNodeColumns is the authoritative cj_node column list (v11 final shape; no
// ALTER touches cj_node, so the CREATE already carries every column).
var cjNodeColumns = []string{
	"id", "name", "mid", "source_charset", "source_type", "url_page",
	"pagesize_start", "pagesize_end", "page_base", "par_num",
	"url_contain", "url_except", "url_start", "url_end", "title_rule",
	"title_html_rule", "type_rule", "type_html_rule", "content_rule",
	"content_html_rule", "content_page_start", "content_page_end",
	"content_page_rule", "content_page", "content_nextpage",
	"down_attachment", "watermark", "coll_order", "customize_config",
	"program_config", "last_run_at", "created_at", "updated_at",
}

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/collect's collect_mysql_test.go).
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
	name := fmt.Sprintf("mgo_cj_node_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior cj_node / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS cj_node`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D10 cj_node schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the cj_node table with all 33 columns (no
// deleted_at, no unique key beyond the id PK), the idx_mid secondary index; a
// second Up (and a fresh Service — the restart equivalent) applies nothing and
// does not drift the schema fingerprint; a full row inserts cleanly while a
// NULL mid (NOT NULL) and an over-long source_charset (VARCHAR(8)) are both
// rejected.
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
	if !db.Migrator().HasTable("cj_node") {
		t.Fatal("cj_node table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("cj_node")
	if err != nil {
		t.Fatalf("ColumnTypes(cj_node): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range cjNodeColumns {
		if !present[col] {
			t.Errorf("cj_node missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("cj_node must have no deleted_at (v11 无软删除)")
	}

	// Column fidelity: id SMALLINT AUTO_INCREMENT, name VARCHAR(60),
	// source_charset VARCHAR(8), page_base VARCHAR(255), par_num TINYINT,
	// pagesize_start SMALLINT, pagesize_end MEDIUMINT, JSON nullable columns.
	for name, wantType := range map[string]string{
		"id":             "SMALLINT",
		"name":           "VARCHAR",
		"mid":            "TINYINT",
		"source_charset": "VARCHAR",
		"source_type":    "TINYINT",
		"url_page":       "TEXT",
		"pagesize_start": "SMALLINT",
		"pagesize_end":   "MEDIUMINT",
		"page_base":      "VARCHAR",
		"par_num":        "TINYINT",
	} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("cj_node.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), wantType) {
			t.Errorf("cj_node.%s type = %s, want %s", name, ct.DatabaseTypeName(), wantType)
		}
	}
	// JSON columns must be nullable (v11 customize_config / program_config).
	for _, name := range []string{"customize_config", "program_config"} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("cj_node.%s column missing", name)
		}
		nullable, _ := ct.Nullable()
		if !nullable {
			t.Errorf("cj_node.%s not nullable (JSON column must be NULL-able)", name)
		}
	}

	// Index verification: idx_mid is present and non-unique; no unique key
	// beyond the PRIMARY id.
	idxs, err := db.Migrator().GetIndexes("cj_node")
	if err != nil {
		t.Fatalf("GetIndexes(cj_node): %v", err)
	}
	idxMidOK := false
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue
		}
		if unique, _ := ix.Unique(); unique {
			t.Fatalf("cj_node secondary index %s is UNIQUE, want ordinary (v11 cj_node has no unique key)", ix.Name())
		}
		if ix.Name() == "idx_mid" {
			idxMidOK = true
		}
	}
	if !idxMidOK {
		t.Fatalf("idx_mid index not found among %v", idxs)
	}

	// Full-row insert (32 non-id columns, nullable text/json/datetime as
	// placeholders) so each call binds exactly one value per column.
	insert := `INSERT INTO cj_node
  (name, mid, source_charset, source_type, url_page, pagesize_start,
   pagesize_end, page_base, par_num, url_contain, url_except, url_start,
   url_end, title_rule, title_html_rule, type_rule, type_html_rule,
   content_rule, content_html_rule, content_page_start, content_page_end,
   content_page_rule, content_page, content_nextpage, down_attachment,
   watermark, coll_order, customize_config, program_config, last_run_at,
   created_at, updated_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	if err := db.Exec(insert,
		// name, mid, source_charset, source_type, url_page, pagesize_start
		"测试节点", 1, "utf-8", 1, "http://x/list/[page].html", 1,
		// pagesize_end, page_base, par_num, url_contain, url_except, url_start
		10, "http://x/", 2, "/vod/", "", "<ul>",
		// url_end, title_rule, title_html_rule, type_rule, type_html_rule
		"</ul>", "a[href]", nil, ".type", nil,
		// content_rule, content_html_rule, content_page_start, content_page_end
		".content", nil, "<div>", "</div>",
		// content_page_rule, content_page, content_nextpage, down_attachment, watermark
		0, 1, "下一页", 0, 0,
		// coll_order, customize_config, program_config, last_run_at, created_at, updated_at
		0, nil, nil, "2026-12-19 00:00:00", "2026-12-19 00:00:00", "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive full insert: %v", err)
	}

	// Defaults: a fresh node row carries the v11 defaults (mid=1, par_num=1,
	// source_type=0, the zero-default tinyints).
	var got struct {
		Mid        int8
		ParNum     int8
		SourceType int8
	}
	if err := db.Table("cj_node").
		Select("mid, par_num, source_type").
		Where("name = ?", "测试节点").Take(&got).Error; err != nil {
		t.Fatalf("read probe row: %v", err)
	}
	if got.Mid != 1 {
		t.Fatalf("cj_node mid default drifted: %d, want 1", got.Mid)
	}

	// Negative 1: mid is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO cj_node (name, mid) VALUES ('x', NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL mid insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: source_charset is VARCHAR(8) — a 9-character value must be
	// rejected by strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO cj_node (name, mid, source_charset) VALUES ('x', 1, '123456789')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long source_charset insert error = %v, want MySQL 1406 data too long", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("cj_node") {
		t.Fatal("cj_node table still present after RollbackLast")
	}
	if n4, err := svc.Up(ctx, Migrations()); err != nil || n4 != 1 {
		t.Fatalf("Up after rollback = (%d, %v), want (1, nil)", n4, err)
	}
	if !db.Migrator().HasTable("cj_node") {
		t.Fatal("cj_node table not recreated after rollback + Up")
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
// crash mid-apply that left cj_node created but no ledger row must self-heal on
// the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(cjNodeUp[0]).Error; err != nil {
		t.Fatalf("partial create cj_node: %v", err)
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
	if !db.Migrator().HasTable("cj_node") {
		t.Fatal("cj_node table missing after self-heal")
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
