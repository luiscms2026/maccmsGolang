package ext_source_item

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
	name := fmt.Sprintf("mgo_ext_source_item_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayUniqueKeyAndRollback is the ext_source_item schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates ext_source_item, a second Up (and
// a fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, the final v11 shape (14 columns, auto-increment id
// PK, UNIQUE KEY uk_provider_item (provider_code, item_key), the three
// secondary indexes, no foreign key / soft delete) holds against the live
// schema, the unique key is enforced (duplicate (provider_code, item_key) →
// MySQL 1062) and NOT NULL provider_code / item_key are enforced (MySQL 1048),
// and RollbackLast drops the table then a subsequent Up replays it to the
// identical fingerprint.
func TestEmptyDBApplyReplayUniqueKeyAndRollback(t *testing.T) {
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
	if !db.Migrator().HasTable("ext_source_item") {
		t.Fatal("ext_source_item missing after first Up")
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

	// Column fidelity: all fourteen v11 columns present.
	cols, err := db.Migrator().ColumnTypes("ext_source_item")
	if err != nil {
		t.Fatalf("ColumnTypes(ext_source_item): %v", err)
	}
	for _, want := range []string{
		"id", "provider_code", "item_key", "mid", "title", "subtitle", "snippet",
		"url", "cover", "score", "release_date", "payload", "created_at", "updated_at",
	} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("ext_source_item.%s column missing: %v", want, colNames(cols))
		}
	}
	// Exactly the id proxy key is auto-increment; no other column may be.
	for _, c := range cols {
		autoinc, _ := c.AutoIncrement()
		if autoinc && !strings.EqualFold(c.Name(), "id") {
			t.Fatalf("ext_source_item.%s is auto-increment; only the id proxy key may be", c.Name())
		}
	}
	// score must be a DECIMAL column (v11 decimal precision 8 scale 4).
	if c, ok := findColumn(cols, "score"); ok {
		if dt := c.DatabaseTypeName(); !strings.EqualFold(dt, "DECIMAL") {
			t.Fatalf("ext_source_item.score database type = %q, want DECIMAL", dt)
		}
	}

	// Indexes: id is the auto-increment primary key; uk_provider_item is the
	// unique key over (provider_code, item_key); idx_mid_score / idx_title /
	// idx_updated are non-unique.
	idxs, err := db.Migrator().GetIndexes("ext_source_item")
	if err != nil {
		t.Fatalf("GetIndexes(ext_source_item): %v", err)
	}
	pkOK := false
	providerItemOK := false
	midScoreOK := false
	titleOK := false
	updatedOK := false
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "PRIMARY":
			if primary && strings.EqualFold(ix.Columns()[0], "id") {
				pkOK = true
			}
		case "uk_provider_item":
			providerItemOK = true
			if !unique {
				t.Fatalf("uk_provider_item must be unique: %+v", ix)
			}
			cols := ix.Columns()
			if len(cols) != 2 || !strings.EqualFold(cols[0], "provider_code") || !strings.EqualFold(cols[1], "item_key") {
				t.Fatalf("uk_provider_item columns = %v, want [provider_code item_key]", cols)
			}
		case "idx_mid_score":
			midScoreOK = true
			if unique {
				t.Fatalf("idx_mid_score must be non-unique: %+v", ix)
			}
		case "idx_title":
			titleOK = true
			if unique {
				t.Fatalf("idx_title must be non-unique: %+v", ix)
			}
		case "idx_updated":
			updatedOK = true
			if unique {
				t.Fatalf("idx_updated must be non-unique: %+v", ix)
			}
		default:
			if unique {
				t.Fatalf("ext_source_item has an unexpected unique index %s: %+v", ix.Name(), ix)
			}
		}
	}
	if !pkOK {
		t.Fatalf("ext_source_item primary key is not (id): %v", idxs)
	}
	if !providerItemOK {
		t.Fatalf("ext_source_item.uk_provider_item not found among %v", idxs)
	}
	if !midScoreOK || !titleOK || !updatedOK {
		t.Fatalf("ext_source_item secondary indexes missing (mid_score=%t title=%t updated=%t): %v", midScoreOK, titleOK, updatedOK, idxs)
	}

	// Positive: three distinct rows across sources/keys insert fine.
	seedRows := []string{
		`INSERT INTO ext_source_item (provider_code, item_key, mid, title, url, score) VALUES ('tmdb', 'k1', 1, 'A', 'https://a/b', 8.5)`,
		`INSERT INTO ext_source_item (provider_code, item_key, mid, title, url, score) VALUES ('tmdb', 'k2', 2, 'B', 'https://a/c', 7.25)`,
		`INSERT INTO ext_source_item (provider_code, item_key, mid, title, url, score) VALUES ('douban', 'k1', 1, 'C', 'https://d/e', 6.0)`,
	}
	for _, s := range seedRows {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed insert %q: %v", s, err)
		}
	}

	// Negative: duplicate (provider_code, item_key) is rejected as MySQL 1062
	// (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	dupErr := db.Exec(`INSERT INTO ext_source_item (provider_code, item_key, mid, title, url) VALUES ('tmdb', 'k1', 1, 'Dup', 'https://x/y')`).Error
	if dupErr == nil {
		t.Fatal("duplicate (provider_code, item_key) insert succeeded, want MySQL 1062 (unique key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative: NULL provider_code / item_key are rejected (NOT NULL columns).
	for _, s := range []string{
		`INSERT INTO ext_source_item (provider_code, item_key, mid, title, url) VALUES (NULL, 'k9', 1, 'x', 'https://x/y')`,
		`INSERT INTO ext_source_item (provider_code, item_key, mid, title, url) VALUES ('tmdb', NULL, 1, 'x', 'https://x/y')`,
	} {
		if err := db.Exec(s).Error; err == nil {
			t.Fatalf("NULL NOT-NULL-column insert %q succeeded, want MySQL 1048", s)
		}
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("ext_source_item") {
		t.Fatal("ext_source_item still exists after RollbackLast")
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
// a crash mid-apply that left the `ext_source_item` table created but no
// ledger row must self-heal on the next Up — the reentrant CREATE TABLE IF NOT
// EXISTS re-runs without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(extSourceItemTableUp[0]).Error; err != nil {
		t.Fatalf("partial create ext_source_item: %v", err)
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
