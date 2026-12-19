package aimemberquotausage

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
// deliberately reused (not a dedicated AIMEMBERQUOTAUSAGE_TEST_MYSQL_DSN)
// because the integration snapshot harness (docs/reference/logs/continuous/*/verify.sh)
// exports MYSQL_DSN for the whole server module and treats any skip as a
// failure — a dedicated env var would silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and conditional-update charge/refund assertions"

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
	name := fmt.Sprintf("mgo_aimemberquotausage_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior ai_member_quota_usage / schema_migrations so the
// test starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ai_member_quota_usage`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndConditionalUpdateContract is the D14 schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the ai_member_quota_usage table with all 4
// columns and the composite PRIMARY KEY (user_id, day), a second Up (and a
// fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, the composite PK is enforced (duplicate (user_id,day)
// is rejected, INSERT IGNORE is idempotent), and the guarded conditional-update
// charge/refund contract holds: a charge only lands when used+n<=limit, an
// overshoot affects 0 rows, and a refund never takes used below 0
// (AiMemberQuotaService.php:131-146 charge() / refund()).
func TestEmptyDBReplayAndConditionalUpdateContract(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("ai_member_quota_usage") {
		t.Fatal("ai_member_quota_usage table missing after first Up")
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

	// Column-shape verification: every owned column exists, and deleted_at /
	// id do not (14-ai.md:36 硬删除 + 条件更新幂等, no soft delete, composite PK
	// has no surrogate id).
	cols, err := db.Migrator().ColumnTypes("ai_member_quota_usage")
	if err != nil {
		t.Fatalf("ColumnTypes(ai_member_quota_usage): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{"user_id", "day", "used", "updated_at"} {
		if !present[col] {
			t.Errorf("ai_member_quota_usage missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ai_member_quota_usage must have no deleted_at (14-ai.md:36 无软删除)")
	}
	if present["id"] {
		t.Errorf("ai_member_quota_usage must have no surrogate id column (composite PK user_id,day)")
	}

	// Composite-PK verification: the primary key is (user_id, day); the only
	// index is the PRIMARY key (v11 has no secondary index on this table).
	idxs, err := db.Migrator().GetIndexes("ai_member_quota_usage")
	if err != nil {
		t.Fatalf("GetIndexes(ai_member_quota_usage): %v", err)
	}
	if len(idxs) != 1 || idxs[0].Name() != "PRIMARY" {
		t.Fatalf("ai_member_quota_usage indexes = %v, want exactly [PRIMARY]", idxs)
	}

	// Composite-PK uniqueness + INSERT IGNORE idempotency (EnsureUsageRow
	// contract): a duplicate (user_id, day) insert is rejected with MySQL 1062;
	// INSERT IGNORE of the same key is a no-op and never creates a second row.
	if err := db.Exec(
		`INSERT INTO ai_member_quota_usage (user_id, day, used, updated_at) VALUES (?, ?, ?, ?)`,
		42, 20261216, 0, "2026-12-16 00:00:00",
	).Error; err != nil {
		t.Fatalf("first insert: %v", err)
	}
	dupErr := db.Exec(
		`INSERT INTO ai_member_quota_usage (user_id, day, used, updated_at) VALUES (?, ?, ?, ?)`,
		42, 20261216, 0, "2026-12-16 00:00:00",
	).Error
	if dupErr == nil {
		t.Fatal("duplicate (user_id, day) insert succeeded, want MySQL 1062 rejection")
	}
	// TranslateError is enabled on the test DB, so the driver's MySQL 1062 is
	// surfaced as gorm.ErrDuplicatedKey (the raw *mysql.MySQLError is not
	// wrapped by the translator).
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
	if err := db.Exec(
		`INSERT IGNORE INTO ai_member_quota_usage (user_id, day, used, updated_at) VALUES (?, ?, ?, ?)`,
		42, 20261216, 0, "2026-12-16 00:05:00",
	).Error; err != nil {
		t.Fatalf("INSERT IGNORE: %v", err)
	}
	var rowCount int64
	if err := db.Raw(`SELECT COUNT(*) FROM ai_member_quota_usage WHERE user_id = ? AND day = ?`, 42, 20261216).Scan(&rowCount).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("usage rows for (42,20261216) = %d, want 1 (INSERT IGNORE idempotent)", rowCount)
	}

	// Charge contract (AiMemberQuotaService::charge): the guarded conditional
	// UPDATE lands only when used+n<=limit. Reset used to 0 first.
	if err := db.Exec(`UPDATE ai_member_quota_usage SET used = 0 WHERE user_id = ? AND day = ?`, 42, 20261216).Error; err != nil {
		t.Fatalf("reset used: %v", err)
	}
	const limit = 5
	now := "2026-12-16 00:10:00"
	res := db.Exec(
		`UPDATE ai_member_quota_usage SET used = used + ?, updated_at = ? WHERE user_id = ? AND day = ? AND used + ? <= ?`,
		3, now, 42, 20261216, 3, limit,
	)
	if res.Error != nil {
		t.Fatalf("charge 3: %v", res.Error)
	}
	if res.RowsAffected != 1 {
		t.Fatalf("charge 3 affected %d rows, want 1", res.RowsAffected)
	}

	// Overshoot: 3+3 > 5 → 0 rows matched, used stays 3.
	res = db.Exec(
		`UPDATE ai_member_quota_usage SET used = used + ?, updated_at = ? WHERE user_id = ? AND day = ? AND used + ? <= ?`,
		3, now, 42, 20261216, 3, limit,
	)
	if res.Error != nil {
		t.Fatalf("overshoot charge: %v", res.Error)
	}
	if res.RowsAffected != 0 {
		t.Fatalf("overshoot charge affected %d rows, want 0 (余额不足不超扣)", res.RowsAffected)
	}

	var used int
	if err := db.Raw(`SELECT used FROM ai_member_quota_usage WHERE user_id = ? AND day = ?`, 42, 20261216).Row().Scan(&used); err != nil {
		t.Fatalf("read used after charge/overshoot: %v", err)
	}
	if used != 3 {
		t.Fatalf("used after charge/overshoot = %d, want 3", used)
	}

	// Refund contract (AiMemberQuotaService::refund): adds back, never below 0.
	res = db.Exec(
		`UPDATE ai_member_quota_usage SET used = CASE WHEN used >= ? THEN used - ? ELSE 0 END, updated_at = ? WHERE user_id = ? AND day = ?`,
		3, 3, now, 42, 20261216,
	)
	if res.Error != nil {
		t.Fatalf("refund 3: %v", res.Error)
	}
	if err := db.Raw(`SELECT used FROM ai_member_quota_usage WHERE user_id = ? AND day = ?`, 42, 20261216).Row().Scan(&used); err != nil {
		t.Fatalf("read used after refund: %v", err)
	}
	if used != 0 {
		t.Fatalf("used after refund = %d, want 0", used)
	}

	// Over-refund: used stays 0 (never below 0).
	res = db.Exec(
		`UPDATE ai_member_quota_usage SET used = CASE WHEN used >= ? THEN used - ? ELSE 0 END, updated_at = ? WHERE user_id = ? AND day = ?`,
		3, 3, now, 42, 20261216,
	)
	if res.Error != nil {
		t.Fatalf("over-refund: %v", res.Error)
	}
	if err := db.Raw(`SELECT used FROM ai_member_quota_usage WHERE user_id = ? AND day = ?`, 42, 20261216).Row().Scan(&used); err != nil {
		t.Fatalf("read used after over-refund: %v", err)
	}
	if used != 0 {
		t.Fatalf("used after over-refund = %d, want 0 (退还不低于 0)", used)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left ai_member_quota_usage created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// statement re-runs without error and the ledger version is applied, ending in
// the identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(aiMemberQuotaUsageUp[0]).Error; err != nil {
		t.Fatalf("partial create ai_member_quota_usage: %v", err)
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
