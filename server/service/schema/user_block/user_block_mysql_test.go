package user_block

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
// deliberately reused (not a dedicated USER_BLOCK_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as service/schema/ai_response_feedback,
// themedisplay and collect).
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
	name := fmt.Sprintf("mgo_user_block_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior user_block / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS user_block`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// colInfo is one information_schema.COLUMNS row for user_block, used for exact
// column type/nullability/default assertions.
type colInfo struct {
	Name         string
	DataType     string
	ColType      string
	Nullable     string
	DefaultValue *string
	ColKey       string
	Extra        string
}

// getCol returns the information_schema.COLUMNS metadata for one user_block
// column, failing the test if the column is absent or the query fails.
func getCol(t *testing.T, db *gorm.DB, name string) colInfo {
	t.Helper()
	var rows []colInfo
	err := db.Raw(`SELECT
  COLUMN_NAME AS name,
  DATA_TYPE AS data_type,
  COLUMN_TYPE AS col_type,
  IS_NULLABLE AS nullable,
  COLUMN_DEFAULT AS default_value,
  COLUMN_KEY AS col_key,
  EXTRA AS extra
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_block' AND COLUMN_NAME = ?`, name).Scan(&rows).Error
	if err != nil {
		t.Fatalf("query information_schema.COLUMNS for %s: %v", name, err)
	}
	if len(rows) == 0 {
		t.Fatalf("user_block.%s column missing from information_schema.COLUMNS", name)
	}
	return rows[0]
}

// TestEmptyDBApplyReplayAndShape is the D11 user_block schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table with the v11 column set and the
// composite primary key, a second Up (and a fresh Service — the restart
// equivalent) applies nothing and does not drift the schema fingerprint, the
// exact v11 shape holds against live information_schema metadata (INT UNSIGNED
// id columns, no surrogate auto-increment id, idx_blocked non-unique), and the
// composite-key idempotency contract is enforced at the DB level (a duplicate
// INSERT without ON DUPLICATE KEY UPDATE is rejected, while the v11
// duplicate(['created_at'])->insert shape refreshes created_at to a single row).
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
	if !db.Migrator().HasTable("user_block") {
		t.Fatal("user_block table missing after first Up")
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

	// Ledger consistency: exactly one version row, with the right version.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// Exact v11 column shape from information_schema: blocker_id/blocked_id are
	// INT UNSIGNED (v11 integer unsigned), created_at is DATETIME NULL with no
	// default. No surrogate id column may exist.
	assertColumn := func(name, dataType, colType, nullable string) {
		t.Helper()
		c := getCol(t, db, name)
		if c.DataType != dataType {
			t.Errorf("user_block.%s DATA_TYPE = %q, want %q", name, c.DataType, dataType)
		}
		if colType != "" && c.ColType != colType {
			t.Errorf("user_block.%s COLUMN_TYPE = %q, want %q", name, c.ColType, colType)
		}
		if c.Nullable != nullable {
			t.Errorf("user_block.%s IS_NULLABLE = %q, want %q", name, c.Nullable, nullable)
		}
		if strings.Contains(strings.ToLower(c.Extra), "auto_increment") {
			t.Errorf("user_block.%s must not be auto_increment (composite PK, no surrogate id)", name)
		}
	}
	assertColumn("blocker_id", "int", "int unsigned", "NO")
	assertColumn("blocked_id", "int", "int unsigned", "NO")
	assertColumn("created_at", "datetime", "", "YES")

	// No surrogate id column exists at all.
	var idCount int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_block' AND COLUMN_NAME = 'id'`).Scan(&idCount).Error; err != nil {
		t.Fatalf("probe id column: %v", err)
	}
	if idCount != 0 {
		t.Fatal("user_block must not have a surrogate id column (v11 'id' => false)")
	}

	// Index fidelity: PRIMARY(blocker_id, blocked_id) and non-unique
	// idx_blocked(blocked_id). No UNIQUE key besides the primary.
	idxs, err := db.Migrator().GetIndexes("user_block")
	if err != nil {
		t.Fatalf("GetIndexes(user_block): %v", err)
	}
	indexColumns := map[string][]string{}
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		indexColumns[ix.Name()] = ix.Columns()
		if unique && !primary {
			t.Fatalf("user_block has an unexpected unique index %s: %+v", ix.Name(), ix)
		}
	}
	if got := strings.Join(indexColumns["PRIMARY"], ","); got != "blocker_id,blocked_id" {
		t.Fatalf("PRIMARY columns = %q, want %q", got, "blocker_id,blocked_id")
	}
	if got := strings.Join(indexColumns["idx_blocked"], ","); got != "blocked_id" {
		t.Fatalf("idx_blocked columns = %q, want %q", got, "blocked_id")
	}

	// Composite-key idempotency (positive): a plain duplicate INSERT on the same
	// (blocker_id, blocked_id) is rejected (1062) — the PK is the idempotency
	// guard.
	ins := `INSERT INTO user_block (blocker_id, blocked_id, created_at) VALUES (1, 2, ?)`
	if err := db.Exec(ins, "2000-01-01 00:00:00").Error; err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := db.Exec(ins, "2001-01-01 00:00:00").Error; err == nil {
		t.Fatal("duplicate (1,2) insert without ON DUPLICATE KEY UPDATE should be rejected by the composite PK")
	} else if !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		t.Fatalf("duplicate insert error = %v, want duplicate-entry (1062)", err)
	}

	// v11 duplicate(['created_at'])->insert shape (positive): the idempotent
	// block refreshes created_at to a single row, never a second row.
	if err := db.Exec(`INSERT INTO user_block (blocker_id, blocked_id, created_at) VALUES (3, 4, '2002-01-01 00:00:00') ON DUPLICATE KEY UPDATE created_at = VALUES(created_at)`).Error; err != nil {
		t.Fatalf("idempotent first insert (3,4): %v", err)
	}
	if err := db.Exec(`INSERT INTO user_block (blocker_id, blocked_id, created_at) VALUES (3, 4, '2003-01-01 00:00:00') ON DUPLICATE KEY UPDATE created_at = VALUES(created_at)`).Error; err != nil {
		t.Fatalf("idempotent second insert (3,4): %v", err)
	}
	var n34 int64
	if err := db.Table("user_block").Where("blocker_id = 3 AND blocked_id = 4").Count(&n34).Error; err != nil {
		t.Fatalf("count (3,4): %v", err)
	}
	if n34 != 1 {
		t.Fatalf("(3,4) row count = %d, want 1 (idempotent duplicate->insert)", n34)
	}
	var refreshed string
	if err := db.Table("user_block").Where("blocker_id = 3 AND blocked_id = 4").Select("created_at").Scan(&refreshed).Error; err != nil {
		t.Fatalf("read (3,4) created_at: %v", err)
	}
	if !strings.Contains(refreshed, "2003-01-01") {
		t.Fatalf("(3,4) created_at after duplicate->insert = %q, want refreshed to 2003-01-01", refreshed)
	}

	// Distinct rows coexist (negative guard: the PK is per-pair, not a global
	// single-row limit).
	if err := db.Exec(`INSERT INTO user_block (blocker_id, blocked_id, created_at) VALUES (1, 3, '2004-01-01 00:00:00')`).Error; err != nil {
		t.Fatalf("distinct pair (1,3) insert: %v", err)
	}
	var total int64
	if err := db.Table("user_block").Count(&total).Error; err != nil {
		t.Fatalf("count user_block: %v", err)
	}
	if total != 3 { // (1,2), (3,4), (1,3)
		t.Fatalf("user_block total rows = %d, want 3", total)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left user_block created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(userBlockUp[0]).Error; err != nil {
		t.Fatalf("partial create user_block: %v", err)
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
// applying the migration, RollbackLast removes the user_block table and its
// version record, and a subsequent Up re-creates it to the identical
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
	if db.Migrator().HasTable("user_block") {
		t.Fatal("user_block still exists after RollbackLast")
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
