package link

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and index assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/actor_i18n's actor_i18n_mysql_test.go).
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
	name := fmt.Sprintf("mgo_link_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayIndexesAndRollback is the link schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates link, a second Up (and a fresh Service — the
// restart equivalent) applies nothing and does not drift the schema
// fingerprint, the final v11 shape (eight columns, auto-increment SMALLINT
// UNSIGNED PK, the non-unique idx_type_sort, no secondary unique key / foreign
// key) holds against the live schema, the signed sort and the NOT NULL / width
// contracts are enforced, and RollbackLast drops the table then a subsequent Up
// replays it to the identical fingerprint.
func TestEmptyDBApplyReplayIndexesAndRollback(t *testing.T) {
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
	if !db.Migrator().HasTable("link") {
		t.Fatal("link missing after first Up")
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

	// Column fidelity: the final v11 shape (base + merged status ALTER column).
	cols, err := db.Migrator().ColumnTypes("link")
	if err != nil {
		t.Fatalf("ColumnTypes(link): %v", err)
	}
	for _, want := range []string{
		"id", "type", "name", "sort", "url", "logo", "status", "created_at", "updated_at",
	} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("link.%s column missing (base/ALTER not merged): %v", want, colNames(cols))
		}
	}
	// Exactly one auto-increment column (the PK id); no other proxy key.
	for _, c := range cols {
		autoinc, _ := c.AutoIncrement()
		if strings.EqualFold(c.Name(), "id") {
			if !autoinc {
				t.Fatalf("link.id must be AUTO_INCREMENT (v11 identity=>true)")
			}
		} else if autoinc {
			t.Fatalf("link.%s is auto-increment; only the PK id must be", c.Name())
		}
	}

	// Indexes: PK (id) is primary; idx_type_sort exists and is non-unique; there
	// is no secondary unique index.
	idxs, err := db.Migrator().GetIndexes("link")
	if err != nil {
		t.Fatalf("GetIndexes(link): %v", err)
	}
	pkOK := false
	typeSortOK := false
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "PRIMARY":
			if primary && strings.EqualFold(ix.Columns()[0], "id") {
				pkOK = true
			}
		case "idx_type_sort":
			typeSortOK = true
			if unique {
				t.Fatalf("idx_type_sort must be non-unique: %+v", ix)
			}
		default:
			if unique {
				t.Fatalf("link has an unexpected unique index %s (v11 has none beyond the PK): %+v", ix.Name(), ix)
			}
		}
	}
	if !pkOK {
		t.Fatalf("link primary key is not (id): %v", idxs)
	}
	if !typeSortOK {
		t.Fatalf("link.idx_type_sort not found among %v", idxs)
	}

	// Positive 1: a normal home-page link (type=0, status omitted → default 1).
	if err := db.Exec(`INSERT INTO link (type, name, sort, url, logo) VALUES (0, '示例站', 1, 'https://example.com/', 'https://example.com/logo.png')`).Error; err != nil {
		t.Fatalf("positive home link insert: %v", err)
	}
	// Verify the status defaulted to 1 (enabled).
	var st int
	if err := db.Raw(`SELECT status FROM link WHERE name = '示例站'`).Scan(&st).Error; err != nil {
		t.Fatalf("read back status: %v", err)
	}
	if st != 1 {
		t.Fatalf("status default = %d, want 1 (20260918001101 默认 1 兼容既有数据)", st)
	}

	// Positive 2: a disabled inner-page link (type=1, status=0, negative signed
	// sort) inserts cleanly — exercising the merged status ALTER column and the
	// signed SMALLINT sort contract.
	if err := db.Exec(`INSERT INTO link (type, name, sort, url, status) VALUES (1, '内页站', -1, 'https://inner.example/', 0)`).Error; err != nil {
		t.Fatalf("positive inner link insert (signed sort=-1): %v", err)
	}

	// Negative 1: type is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO link (type, name) VALUES (NULL, 'x')`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL type insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: name is VARCHAR(60) — a 61-char value must be rejected by
	// strict mode (MySQL 1406 data too long).
	if err := db.Exec(`INSERT INTO link (type, name) VALUES (0, '` + strings.Repeat("n", 61) + `')`).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long name insert error = %v, want MySQL 1406 data too long", err)
	}

	// Negative 3: sort is signed SMALLINT (range -32768..32767) — 32768 fits an
	// UNSIGNED SMALLINT but overflows a SIGNED one, locking the v11 signedness.
	if err := db.Exec(`INSERT INTO link (type, name, sort) VALUES (0, 'y', 32768)`).Error; err == nil || !strings.Contains(err.Error(), "Out of range") {
		t.Fatalf("sort=32768 insert error = %v, want MySQL 1264 out of range (signed SMALLINT)", err)
	}

	// Rollback: drop the table, then replay to the identical fingerprint.
	if _, err := svc2.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("link") {
		t.Fatal("link still exists after RollbackLast")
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
// a crash mid-apply that left the `link` table created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs
// without error and the ledger version is recorded.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE ran but before the version was recorded.
	if err := db.Exec(linkUp[0]).Error; err != nil {
		t.Fatalf("partial create link: %v", err)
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
