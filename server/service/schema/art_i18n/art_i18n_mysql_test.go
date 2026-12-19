package arti18n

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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and composite-primary-key assertions"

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
	name := fmt.Sprintf("mgo_art_i18n_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndCompositePrimaryKey is the D03 art_i18n schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates art_i18n, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the v11 shape (every base column, no unconsumed ALTER
// columns) holds against the live schema, and the composite PRIMARY KEY
// (art_id, lang) is enforced (a duplicate insert is rejected as MySQL 1062).
func TestEmptyDBApplyReplayAndCompositePrimaryKey(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single art_i18n migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("art_i18n") {
		t.Fatal("art_i18n table missing after first Up")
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

	// v11 base-shape fidelity: every base column is present.
	cols, err := db.Migrator().ColumnTypes("art_i18n")
	if err != nil {
		t.Fatalf("ColumnTypes(art_i18n): %v", err)
	}
	for _, want := range []string{"art_id", "lang", "name", "sub", "blurb", "remarks", "content", "status", "source", "updated_at"} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("art_i18n.%s column missing: %v", want, colNames(cols))
		}
	}

	// "需核增量" negative: the unconsumed ALTER columns (issue #742 tag/class,
	// issue #792 title/note) must be absent — they have no Go consumer and are
	// not in domains/03-catalog.md §B.
	for _, absent := range []string{"tag", "class", "title", "note"} {
		if _, ok := findColumn(cols, absent); ok {
			t.Fatalf("art_i18n unexpectedly has unconsumed column %q (ALTER merged): %v", absent, colNames(cols))
		}
	}

	// Composite PRIMARY KEY (art_id, lang): the PRIMARY index covers exactly
	// (art_id, lang).
	idxs, err := db.Migrator().GetIndexes("art_i18n")
	if err != nil {
		t.Fatalf("GetIndexes(art_i18n): %v", err)
	}
	pkOK := false
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		if primary {
			pkCols := ix.Columns()
			if len(pkCols) == 2 &&
				((strings.EqualFold(pkCols[0], "art_id") && strings.EqualFold(pkCols[1], "lang")) ||
					(strings.EqualFold(pkCols[0], "lang") && strings.EqualFold(pkCols[1], "art_id"))) {
				pkOK = true
			}
		}
	}
	if !pkOK {
		t.Fatalf("art_i18n primary key is not (art_id, lang): %v", idxs)
	}

	// Enforce at the DB level: a duplicate (art_id, lang) insert is rejected as
	// MySQL 1062 (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	seed := `INSERT INTO art_i18n (art_id, lang, name, sub, blurb, remarks, content, status, source, updated_at)
		VALUES (1, 'en', 'Probe Title', '', '', '', NULL, 0, 'manual', NULL)`
	if err := db.Exec(seed).Error; err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	dup := `INSERT INTO art_i18n (art_id, lang, name, sub, blurb, remarks, content, status, source, updated_at)
		VALUES (1, 'en', 'Duplicate Title', '', '', '', NULL, 0, 'manual', NULL)`
	dupErr := db.Exec(dup).Error
	if dupErr == nil {
		t.Fatal("duplicate (art_id, lang) insert succeeded, want MySQL 1062 (composite primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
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
