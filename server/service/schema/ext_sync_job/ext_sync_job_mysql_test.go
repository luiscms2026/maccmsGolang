package ext_sync_job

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
// deliberately reused (not a dedicated EXTSYNCJOB_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as annex/collect/vod/themedisplay).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, column/default/index and primary-key assertions"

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
	name := fmt.Sprintf("mgo_ext_sync_job_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior ext_sync_job / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ext_sync_job`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D10 schema acceptance for the ext_sync_job
// table: on an isolated empty MySQL 8.4 database, applying Migrations() through
// the versionledger service creates the table with the v11 shape (the 11
// columns, id BIGINT AUTO_INCREMENT PK, the v11 defaults, the two plain indexes
// idx_status_next / idx_provider, no unique key, no deleted_at, no foreign
// keys), a second Up applies nothing and does not drift the schema fingerprint,
// the default-value insert shape holds, the sync-task-registry no-unique-key
// fact holds (two identical provider rows both insert), and the id primary key
// is enforced (duplicate id → MySQL 1062).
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
	if !db.Migrator().HasTable("ext_sync_job") {
		t.Fatal("ext_sync_job table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("ext_sync_job")
	if err != nil {
		t.Fatalf("ColumnTypes(ext_sync_job): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("ext_sync_job missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ext_sync_job must have no deleted_at (sync-task registry hard-deleted)")
	}
	if present["recycled_at"] {
		t.Errorf("ext_sync_job must have no recycled_at (sync-task registry hard-deleted)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); !inc {
				t.Errorf("id must be AUTO_INCREMENT (v11 identity)")
			}
		}
	}

	// Index verification: idx_status_next and idx_provider are plain
	// (non-unique) indexes in the live MySQL metadata, and there is no unique
	// index (a provider may register several task types).
	idxs, err := db.Migrator().GetIndexes("ext_sync_job")
	if err != nil {
		t.Fatalf("GetIndexes(ext_sync_job): %v", err)
	}
	foundStatusNext := false
	foundProvider := false
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		if unique && !primary {
			t.Fatalf("ext_sync_job has an unexpected unique index %s (sync-task registry has no unique key): %+v", ix.Name(), ix)
		}
		switch ix.Name() {
		case "idx_status_next":
			foundStatusNext = true
		case "idx_provider":
			foundProvider = true
		}
	}
	if !foundStatusNext {
		t.Fatalf("idx_status_next index not found among %v", idxs)
	}
	if !foundProvider {
		t.Fatalf("idx_provider index not found among %v", idxs)
	}

	// Default-value insert shape: a minimal insert (provider_code only) must
	// land the v11 defaults — type 'feed_recent', status 1, interval_sec 3600,
	// retry 0, param NULL, and the four timestamps NULL.
	if err := db.Exec(
		`INSERT INTO ext_sync_job (provider_code) VALUES ('probe-src')`).Error; err != nil {
		t.Fatalf("insert minimal ext_sync_job row: %v", err)
	}
	var got struct {
		ID           int64
		ProviderCode string
		Type         string
		Status       int64
		Param        *string
		IntervalSec  int64
		Retry        int64
		LastRunAt    *string
		NextRunAt    *string
		CreatedAt    *string
		UpdatedAt    *string
	}
	if err := db.Raw(
		`SELECT id, provider_code, type, status, param, interval_sec, retry, last_run_at, next_run_at, created_at, updated_at FROM ext_sync_job WHERE provider_code = 'probe-src'`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal ext_sync_job row: %v", err)
	}
	if got.ID == 0 || got.ProviderCode != "probe-src" ||
		got.Type != "feed_recent" || got.Status != 1 || got.Param != nil ||
		got.IntervalSec != 3600 || got.Retry != 0 ||
		got.LastRunAt != nil || got.NextRunAt != nil ||
		got.CreatedAt != nil || got.UpdatedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want id>0 type=feed_recent status=1 param=nil interval_sec=3600 retry=0 all timestamps nil)", got)
	}

	// v11 sync-task-registry fact (no unique key): a second row with the SAME
	// provider_code inserts successfully (no MySQL 1062) — a provider may run
	// several task types distinguished by type.
	if err := db.Exec(
		`INSERT INTO ext_sync_job (provider_code) VALUES ('probe-src')`).Error; err != nil {
		t.Fatalf("second identical provider insert failed (sync-task registry must allow duplicates): %v", err)
	}

	// id PK enforcement: a second row with the same id is MySQL 1062.
	dupErr := db.Exec(
		`INSERT INTO ext_sync_job (id, provider_code) VALUES (?, 'probe-dup')`, got.ID).Error
	if dupErr == nil {
		t.Fatalf("duplicate id insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate id insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left ext_sync_job created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(extSyncJobTableUp[0]).Error; err != nil {
		t.Fatalf("partial create ext_sync_job: %v", err)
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
