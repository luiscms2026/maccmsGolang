package image_sync_failure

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
// deliberately reused (not a dedicated IMAGE_SYNC_FAILURE_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness (same convention as
// service/schema/annex/collect/vod/themedisplay).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and shape assertions"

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
	name := fmt.Sprintf("mgo_image_sync_failure_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior image_sync_failure / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS image_sync_failure`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBApplyReplayAndShape is the image_sync_failure schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table with the v11 column set, the
// UNIQUE KEY uk_mid_rid_field, and the attempts default of 1; a second Up (and
// a fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint; the unique key enforces the one-row-per-(mid,rid,
// field) contract and the INSERT ... ON DUPLICATE KEY UPDATE attempts+1 upsert
// (the v11 ImageSyncFailureRecorder semantics); and the ledger records exactly
// one version row.
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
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
	if !db.Migrator().HasTable("image_sync_failure") {
		t.Fatal("image_sync_failure table missing after first Up")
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

	// Column-shape verification: every owned column exists, id is AUTO_INCREMENT,
	// and there is no soft-delete column.
	cols, err := db.Migrator().ColumnTypes("image_sync_failure")
	if err != nil {
		t.Fatalf("ColumnTypes(image_sync_failure): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("image_sync_failure missing column %q", col)
		}
	}
	if present["deleted_at"] || present["recycled_at"] {
		t.Errorf("image_sync_failure must have no soft-delete column (成功即删行)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); !inc {
				t.Errorf("id must be AUTO_INCREMENT (v11 identity)")
			}
		}
	}

	// Index verification: uk_mid_rid_field is the single UNIQUE key on exactly
	// (mid, rid, field).
	idxs, err := db.Migrator().GetIndexes("image_sync_failure")
	if err != nil {
		t.Fatalf("GetIndexes(image_sync_failure): %v", err)
	}
	foundUK := false
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		if unique && !primary {
			if ix.Name() != "uk_mid_rid_field" {
				t.Fatalf("unexpected unique index %s (v11 only declares uk_mid_rid_field): %+v", ix.Name(), ix)
			}
			foundUK = true
		}
	}
	if !foundUK {
		t.Fatalf("uk_mid_rid_field unique index not found among %v", idxs)
	}
	uk, ok := indexByName(idxs, "uk_mid_rid_field")
	if !ok {
		t.Fatalf("uk_mid_rid_field missing from %v", idxs)
	}
	if got := strings.Join(uk.Columns(), ","); got != "mid,rid,field" {
		t.Fatalf("uk_mid_rid_field columns = %q, want %q", got, "mid,rid,field")
	}

	// v11 recorder contract: a repeat failure for the same (mid, rid, field)
	// must upsert via attempts+1, never insert a second row. The unique key is
	// what makes the ON DUPLICATE KEY UPDATE path fire.
	seed := `INSERT INTO image_sync_failure (mid, rid, field, url, reason) VALUES (1, 100, 'pic', 'http://a/b.jpg', 'network')
ON DUPLICATE KEY UPDATE attempts = attempts + 1, url = VALUES(url), reason = VALUES(reason), failed_at = NOW()`
	if err := db.Exec(seed).Error; err != nil {
		t.Fatalf("seed upsert: %v", err)
	}
	if err := db.Exec(seed).Error; err != nil {
		t.Fatalf("repeat upsert should succeed (attempts+1), got %v", err)
	}
	var got struct {
		Attempts int64
		URL      string
	}
	if err := db.Raw(
		`SELECT attempts, url FROM image_sync_failure WHERE mid = 1 AND rid = 100 AND field = 'pic'`).Scan(&got).Error; err != nil {
		t.Fatalf("read upserted row: %v", err)
	}
	if got.Attempts != 2 || got.URL != "http://a/b.jpg" {
		t.Fatalf("upserted row = %+v, want attempts=2 url='http://a/b.jpg' (attempts+1 单行)", got)
	}
	var n int64
	if err := db.Table("image_sync_failure").Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 1 {
		t.Fatalf("image_sync_failure row count = %d, want 1 (unique key collapses repeat failures)", n)
	}

	// Plain duplicate INSERT (no ON DUPLICATE KEY UPDATE) is MySQL 1062 — the
	// unique key is really enforced, not just the upsert path.
	dupErr := db.Exec(
		`INSERT INTO image_sync_failure (mid, rid, field) VALUES (1, 100, 'pic')`).Error
	if dupErr == nil {
		t.Fatal("duplicate (mid,rid,field) plain insert succeeded, want MySQL 1062")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate (mid,rid,field) insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
}

// indexByName returns the index with the given name (case-sensitive match on
// the MySQL metadata name).
func indexByName(idxs []gorm.Index, name string) (gorm.Index, bool) {
	for _, ix := range idxs {
		if ix.Name() == name {
			return ix, true
		}
	}
	return nil, false
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left image_sync_failure created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(imageSyncFailureUp[0]).Error; err != nil {
		t.Fatalf("partial create image_sync_failure: %v", err)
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

// TestMySQLRollbackDropsTable is a fault/recovery check on reversibility: after
// applying the migration, RollbackLast removes the image_sync_failure table and
// its version record, and a subsequent Up re-creates it to the identical
// fingerprint (the versionledger's rollback-then-replay guarantee).
func TestMySQLRollbackDropsTable(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))
	if _, err := svc.Up(ctx, Migrations()); err != nil {
		t.Fatalf("Up: %v", err)
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before rollback: %v", err)
	}

	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("image_sync_failure") {
		t.Fatal("image_sync_failure still exists after RollbackLast")
	}
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions after rollback: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("recorded versions after rollback = %v, want empty", applied)
	}

	// Replay after rollback reproduces the identical schema.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-Up after rollback = (%d, %v), want (1, nil)", n, err)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("rollback+replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}
}
