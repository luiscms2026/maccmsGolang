package website_i18n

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
// container run (WEBSITE_I18N_TEST_MYSQL_DSN set) executes every assertion for
// real.
const skipMsg = "WEBSITE_I18N_TEST_MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and composite-PK assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// WEBSITE_I18N_TEST_MYSQL_DSN environment variable (a server-level DSN without
// a database name, e.g. root:pw@tcp(mysql:3306)/), creates a dedicated
// throwaway database, and returns a *gorm.DB over it. The test is skipped when
// the DSN is unset (so the unit run stays green without a MySQL) but fails —
// not skips — when it is set and unreachable, per the anti-empty-run convention
// (same as service/schema/vod and service/schema/topic_i18n).
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WEBSITE_I18N_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip(skipMsg)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse WEBSITE_I18N_TEST_MYSQL_DSN: %v", err)
	}
	if cfg.DBName != "" {
		t.Fatalf("WEBSITE_I18N_TEST_MYSQL_DSN must be a server-level DSN without a database name (ending in '/'), got %q", cfg.DBName)
	}

	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("mgo_website_i18n_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayCompositeKeyAndRollback is the website_i18n schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates website_i18n, a second Up (and a
// fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, the final v11 shape (nine base columns + five merged
// 20261010110001 ALTER columns, composite PK (website_id, lang), no secondary
// index / unique key / foreign key / auto-increment) holds against the live
// schema, the composite PK is enforced (duplicate (website_id, lang) → MySQL
// 1062), NULL PK columns are rejected (MySQL 1048), and RollbackLast drops the
// table then a subsequent Up replays it to the identical fingerprint.
func TestEmptyDBApplyReplayCompositeKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("website_i18n") {
		t.Fatal("website_i18n missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: 0 increment, no drift.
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

	// Column fidelity: the final v11 shape (base + merged ALTER columns).
	cols, err := db.Migrator().ColumnTypes("website_i18n")
	if err != nil {
		t.Fatalf("ColumnTypes(website_i18n): %v", err)
	}
	for _, want := range []string{
		"website_id", "lang", "name", "sub", "blurb", "content", "status", "source", "updated_at",
		"area", "language", "tag", "class", "remarks",
	} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("website_i18n.%s column missing (base/ALTER not merged): %v", want, colNames(cols))
		}
	}
	// No auto-increment proxy key anywhere in the live schema.
	for _, c := range cols {
		autoinc, _ := c.AutoIncrement()
		if autoinc {
			t.Fatalf("website_i18n.%s is auto-increment; PK must be the composite (website_id, lang) without a proxy key", c.Name())
		}
	}

	// Indexes: composite PK (website_id, lang) is primary; there is NO secondary
	// index and no secondary unique index (v11 website_i18n block declares none).
	idxs, err := db.Migrator().GetIndexes("website_i18n")
	if err != nil {
		t.Fatalf("GetIndexes(website_i18n): %v", err)
	}
	pkOK := false
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		if ix.Name() == "PRIMARY" {
			if primary && strings.EqualFold(ix.Columns()[0], "website_id") && strings.EqualFold(ix.Columns()[1], "lang") {
				pkOK = true
			}
			continue
		}
		// Any non-primary index is unexpected (website_i18n declares none beyond
		// the PK, unlike actor_i18n's idx_lang_name).
		t.Fatalf("website_i18n has an unexpected secondary index %s (v11 declares none beyond the PK): %+v", ix.Name(), ix)
	}
	if !pkOK {
		t.Fatalf("website_i18n primary key is not (website_id, lang): %v", idxs)
	}

	// Positive: three distinct rows across websites/languages insert fine.
	seedRows := []string{
		`INSERT INTO website_i18n (website_id, lang, name) VALUES (1, 'zh-Hans', '官网')`,
		`INSERT INTO website_i18n (website_id, lang, name) VALUES (1, 'en', 'Official site')`,
		`INSERT INTO website_i18n (website_id, lang, name) VALUES (2, 'en', 'Directory two')`,
	}
	for _, s := range seedRows {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed insert %q: %v", s, err)
		}
	}

	// Positive: the merged ALTER columns (area/language/tag/class/remarks) and
	// the MEDIUMTEXT content accept and store values.
	if err := db.Exec(`INSERT INTO website_i18n (website_id, lang, name, area, language, tag, class, remarks, content) VALUES (3, 'zh-Hans', '站点三', '美国', '英语', '影视,动漫', '电影,剧集', '更新中', '<p>介绍</p>')`).Error; err != nil {
		t.Fatalf("insert with merged ALTER columns + content: %v", err)
	}

	// Negative: duplicate (website_id, lang) is rejected as MySQL 1062 (surfaced
	// as gorm.ErrDuplicatedKey under TranslateError).
	dupErr := db.Exec(`INSERT INTO website_i18n (website_id, lang, name) VALUES (1, 'en', 'Dup')`).Error
	if dupErr == nil {
		t.Fatal("duplicate (website_id, lang) insert succeeded, want MySQL 1062 (composite PK not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative: NULL website_id / NULL lang are rejected (NOT NULL PK columns).
	for _, s := range []string{
		`INSERT INTO website_i18n (website_id, lang, name) VALUES (NULL, 'en', 'x')`,
		`INSERT INTO website_i18n (website_id, lang, name) VALUES (4, NULL, 'x')`,
	} {
		if err := db.Exec(s).Error; err == nil {
			t.Fatalf("NULL PK-column insert %q succeeded, want MySQL 1048", s)
		}
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("website_i18n") {
		t.Fatal("website_i18n still exists after RollbackLast")
	}
	n4, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("replay Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("replay Up applied = %d, want 1", n4)
	}
	fp4, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback replay: %v", err)
	}
	if fp1 != fp4 {
		t.Fatalf("rollback+replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp4)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left the `website_i18n` table created but no ledger
// row must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(websiteI18nTableUp[0]).Error; err != nil {
		t.Fatalf("partial create website_i18n: %v", err)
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
