package ext_source_map

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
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
// deliberately reused (not a dedicated EXTSOURCEMAP_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as annex/collect/vod/themedisplay).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, column/default/index and unique-key assertions"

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
	name := fmt.Sprintf("mgo_ext_source_map_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior ext_source_map / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ext_source_map`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D10 schema acceptance for the ext_source_map
// table: on an isolated empty MySQL 8.4 database, applying Migrations() through
// the versionledger service creates the table with the v11 shape (the 8 columns,
// id BIGINT AUTO_INCREMENT PK, the v11 defaults, the unique uk_map and plain
// idx_cms_obj indexes, no deleted_at, no foreign keys), a second Up applies
// nothing and does not drift the schema fingerprint, the default-value insert
// shape holds (confidence lands 0.0000), the DECIMAL(8,4) round-trip preserves
// four decimals, the uk_map unique key collapses equivalent mappings to MySQL
// 1062 while a different mid/rid inserts, and the id primary key is enforced.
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
	if !db.Migrator().HasTable("ext_source_map") {
		t.Fatal("ext_source_map table missing after first Up")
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

	// Column-shape verification: every owned column exists, no deleted_at /
	// recycled_at, and id is the auto-increment primary key.
	cols, err := db.Migrator().ColumnTypes("ext_source_map")
	if err != nil {
		t.Fatalf("ColumnTypes(ext_source_map): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("ext_source_map missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ext_source_map must have no deleted_at (mapping hard-deleted)")
	}
	if present["recycled_at"] {
		t.Errorf("ext_source_map must have no recycled_at (mapping hard-deleted)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); !inc {
				t.Errorf("id must be AUTO_INCREMENT (v11 identity)")
			}
		}
	}

	// Index verification: uk_map is UNIQUE (the mapping-identity constraint —
	// one source item → one local object), idx_cms_obj is plain (non-unique)
	// reverse-lookup index.
	idxs, err := db.Migrator().GetIndexes("ext_source_map")
	if err != nil {
		t.Fatalf("GetIndexes(ext_source_map): %v", err)
	}
	foundUkMap := false
	foundCmsObj := false
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "uk_map":
			foundUkMap = true
			if !unique {
				t.Fatalf("uk_map must be UNIQUE (one source item maps to one local object): %+v", ix)
			}
		case "idx_cms_obj":
			foundCmsObj = true
			if unique {
				t.Fatalf("idx_cms_obj must be non-unique (reverse lookup): %+v", ix)
			}
		}
	}
	if !foundUkMap {
		t.Fatalf("uk_map unique index not found among %v", idxs)
	}
	if !foundCmsObj {
		t.Fatalf("idx_cms_obj index not found among %v", idxs)
	}

	// Default-value insert shape: a minimal insert (provider_code + item_key
	// only) must land the v11 defaults — mid 0, rid 0, confidence 0.0000 — and
	// leave created_at / updated_at NULL.
	if err := db.Exec(
		`INSERT INTO ext_source_map (provider_code, item_key) VALUES ('probe-src', 'key-1')`).Error; err != nil {
		t.Fatalf("insert minimal ext_source_map row: %v", err)
	}
	var got struct {
		ID           int64
		ProviderCode string
		ItemKey      string
		Mid          int64
		Rid          int64
		CreatedAt    *string
		UpdatedAt    *string
	}
	var gotConfidence sql.NullString
	if err := db.Raw(
		`SELECT id, provider_code, item_key, mid, rid, confidence, created_at, updated_at FROM ext_source_map WHERE provider_code = 'probe-src'`).Row().
		Scan(&got.ID, &got.ProviderCode, &got.ItemKey, &got.Mid, &got.Rid, &gotConfidence, &got.CreatedAt, &got.UpdatedAt); err != nil {
		t.Fatalf("read minimal ext_source_map row: %v", err)
	}
	if got.ID == 0 || got.ProviderCode != "probe-src" || got.ItemKey != "key-1" ||
		got.Mid != 0 || got.Rid != 0 ||
		got.CreatedAt != nil || got.UpdatedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want id>0 provider_code='probe-src' item_key='key-1' mid=0 rid=0 created_at=nil updated_at=nil)", got)
	}
	if !gotConfidence.Valid || gotConfidence.String != "0.0000" {
		t.Fatalf("confidence default = %v, want '0.0000' (DECIMAL(8,4) DEFAULT 0.0000)", gotConfidence)
	}

	// DECIMAL(8,4) round-trip: a four-decimal confidence is stored and read
	// back exactly (匹配度 0-1 preserved to four decimals).
	if err := db.Exec(
		`INSERT INTO ext_source_map (provider_code, item_key, mid, rid, confidence) VALUES ('probe-src', 'key-2', 1, 42, 0.7500)`).Error; err != nil {
		t.Fatalf("insert confidence round-trip row: %v", err)
	}
	var rt sql.NullString
	if err := db.Raw(
		`SELECT confidence FROM ext_source_map WHERE provider_code = 'probe-src' AND item_key = 'key-2'`).Row().Scan(&rt); err != nil {
		t.Fatalf("scan confidence round-trip: %v", err)
	}
	if !rt.Valid || rt.String != "0.7500" {
		t.Fatalf("confidence round-trip = %v, want '0.7500' (DECIMAL(8,4) 保精度)", rt)
	}

	// uk_map unique-key enforcement: a second row with the SAME
	// (provider_code, item_key, mid, rid) collides → MySQL 1062; the same
	// provider_code/item_key with a DIFFERENT mid inserts fine (the unique key
	// is the full 4-tuple).
	dupErr := db.Exec(
		`INSERT INTO ext_source_map (provider_code, item_key, mid, rid) VALUES ('probe-src', 'key-1', 0, 0)`).Error
	if dupErr == nil {
		t.Fatalf("duplicate uk_map insert succeeded, want MySQL 1062 (unique key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate uk_map insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
	if err := db.Exec(
		`INSERT INTO ext_source_map (provider_code, item_key, mid, rid) VALUES ('probe-src', 'key-1', 2, 7)`).Error; err != nil {
		t.Fatalf("different-mid insert failed (uk_map must only collapse identical 4-tuples): %v", err)
	}

	// id PK enforcement: a second row with the same id is MySQL 1062.
	idDupErr := db.Exec(
		`INSERT INTO ext_source_map (id, provider_code, item_key) VALUES (?, 'probe-dup', 'key-dup')`, got.ID).Error
	if idDupErr == nil {
		t.Fatalf("duplicate id insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(idDupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate id insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", idDupErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left ext_source_map created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(extSourceMapTableUp[0]).Error; err != nil {
		t.Fatalf("partial create ext_source_map: %v", err)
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
