package annex

import (
	"context"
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
// deliberately reused (not a dedicated ANNEX_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/annex_tool_execution).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, column/default/index and primary-key assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/themedisplay's themedisplay_mysql_test.go).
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
	name := fmt.Sprintf("mgo_annex_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior annex / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS annex`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D16 schema acceptance for the annex table:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table with the v11 shape (the 12 columns,
// id AUTO_INCREMENT PK, the v11 defaults, UNIQUE KEY uk_hash, KEY idx_path /
// idx_created / idx_mid_rid / idx_mid_created, no deleted_at, no foreign keys),
// a second Up applies nothing and does not drift the schema fingerprint, the
// indexes are present with the right uniqueness, the default-value insert shape
// holds, and the id primary key is enforced (duplicate id → MySQL 1062).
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
	if !db.Migrator().HasTable("annex") {
		t.Fatal("annex table missing after first Up")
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

	// Column-shape verification: every owned column exists, deleted_at / id
	// semantics are correct, and id is the auto-increment primary key.
	cols, err := db.Migrator().ColumnTypes("annex")
	if err != nil {
		t.Fatalf("ColumnTypes(annex): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("annex missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("annex must have no deleted_at (D16 台账表硬删除)")
	}
	if present["recycled_at"] {
		t.Errorf("annex must have no recycled_at (D16 台账表硬删除)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); !inc {
				t.Errorf("id must be AUTO_INCREMENT (v11 identity)")
			}
		}
	}

	// Index verification: uk_hash is unique; idx_path / idx_created /
	// idx_mid_rid / idx_mid_created are plain (non-unique) indexes in the live
	// MySQL metadata.
	idxs, err := db.Migrator().GetIndexes("annex")
	if err != nil {
		t.Fatalf("GetIndexes(annex): %v", err)
	}
	foundHash := false
	foundPath := false
	foundCreated := false
	foundMidRid := false
	foundMidCreated := false
	for _, ix := range idxs {
		switch ix.Name() {
		case "uk_hash":
			if unique, _ := ix.Unique(); !unique {
				t.Fatalf("uk_hash must be a unique index (v11 秒传去重): %+v", ix)
			}
			foundHash = true
		case "idx_path":
			if unique, _ := ix.Unique(); unique {
				t.Fatalf("idx_path must be a plain index, not unique: %+v", ix)
			}
			foundPath = true
		case "idx_created":
			if unique, _ := ix.Unique(); unique {
				t.Fatalf("idx_created must be a plain index, not unique: %+v", ix)
			}
			foundCreated = true
		case "idx_mid_rid":
			if unique, _ := ix.Unique(); unique {
				t.Fatalf("idx_mid_rid must be a plain index, not unique: %+v", ix)
			}
			foundMidRid = true
		case "idx_mid_created":
			if unique, _ := ix.Unique(); unique {
				t.Fatalf("idx_mid_created must be a plain index, not unique: %+v", ix)
			}
			foundMidCreated = true
		}
	}
	if !foundHash {
		t.Fatalf("uk_hash unique index not found among %v", idxs)
	}
	if !foundPath {
		t.Fatalf("idx_path index not found among %v", idxs)
	}
	if !foundCreated {
		t.Fatalf("idx_created index not found among %v", idxs)
	}
	if !foundMidRid {
		t.Fatalf("idx_mid_rid index not found among %v", idxs)
	}
	if !foundMidCreated {
		t.Fatalf("idx_mid_created index not found among %v", idxs)
	}

	// Default-value insert shape: a minimal insert (path only) must land the
	// v11 defaults — disk 'oss', size 0, mime '', ext '', original_name '' —
	// and leave remote_url / hash / mid / rid / created_at NULL.
	if err := db.Exec(
		`INSERT INTO annex (path) VALUES ('uploads/test.key')`).Error; err != nil {
		t.Fatalf("insert minimal annex row: %v", err)
	}
	var got struct {
		ID           int64
		Disk         string
		Path         string
		RemoteURL    *string
		Hash         *string
		Size         int64
		MIME         string
		Ext          string
		OriginalName string
		MID          *int32
		RID          *int64
		CreatedAt    *string
	}
	if err := db.Raw(
		`SELECT id, disk, path, remote_url, hash, size, mime, ext, original_name, mid, rid, created_at FROM annex WHERE path = 'uploads/test.key'`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal annex row: %v", err)
	}
	if got.ID == 0 || got.Disk != "oss" || got.Path != "uploads/test.key" ||
		got.RemoteURL != nil || got.Hash != nil || got.Size != 0 || got.MIME != "" ||
		got.Ext != "" || got.OriginalName != "" || got.MID != nil || got.RID != nil ||
		got.CreatedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want id>0 disk='oss' path set remote_url/hash/mid/rid/created_at=nil size=0 mime='' ext='' original_name='')", got)
	}

	// id PK enforcement: a second row with the same id is MySQL 1062.
	dupErr := db.Exec(
		`INSERT INTO annex (id, path) VALUES (?, ?)`, got.ID, "uploads/dup.key").Error
	if dupErr == nil {
		t.Fatalf("duplicate id insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate id insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left annex created but no ledger row must self-heal on
// the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(annexUp[0]).Error; err != nil {
		t.Fatalf("partial create annex: %v", err)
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
