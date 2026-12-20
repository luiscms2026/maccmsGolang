package coupon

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
// deliberately reused (not a dedicated COUPON_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and coupon-shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/coupon_user's coupon_user_mysql_test.go).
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
	name := fmt.Sprintf("mgo_coupon_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior coupon / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS coupon`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D18 coupon schema acceptance: on an isolated
// empty MySQL 8.4 database, applying Migrations() through the versionledger
// service creates the coupon table with all 15 columns (no updated_at, no
// deleted_at) and the idx_status_time secondary index; a second Up applies
// nothing and does not drift the schema fingerprint; and the column types /
// defaults round-trip a representative row (status=1, type=amount, scene=all,
// per_user=1, total=received=used=0, decimal value stored as DECIMAL(10,2)).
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
	if !db.Migrator().HasTable("coupon") {
		t.Fatal("coupon table missing after first Up")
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

	// Column-shape verification: every owned column exists, and updated_at /
	// deleted_at do not (v11 coupon has neither).
	cols, err := db.Migrator().ColumnTypes("coupon")
	if err != nil {
		t.Fatalf("ColumnTypes(coupon): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range couponColumns {
		if !present[col] {
			t.Errorf("coupon missing column %q", col)
		}
	}
	if present["updated_at"] {
		t.Errorf("coupon must have no updated_at (v11 coupon block has none)")
	}
	if present["deleted_at"] {
		t.Errorf("coupon must have no deleted_at (v11 无软删除)")
	}

	// Column fidelity: id is INT UNSIGNED AUTO_INCREMENT, value/min_price are
	// DECIMAL, target is JSON, status TINYINT UNSIGNED, name/type/scene VARCHAR.
	for name, wantType := range map[string]string{
		"id":         "INT",
		"name":       "VARCHAR",
		"type":       "VARCHAR",
		"value":      "DECIMAL",
		"min_price":  "DECIMAL",
		"scene":      "VARCHAR",
		"target":     "JSON",
		"total":      "INT",
		"received":   "INT",
		"used":       "INT",
		"per_user":   "INT",
		"status":     "TINYINT",
		"created_at": "DATETIME",
	} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("coupon.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), wantType) {
			t.Errorf("coupon.%s type = %s, want %s", name, ct.DatabaseTypeName(), wantType)
		}
	}

	// Index verification: idx_status_time is a non-unique secondary index over
	// (status, start_at, end_at).
	idxs, err := db.Migrator().GetIndexes("coupon")
	if err != nil {
		t.Fatalf("GetIndexes(coupon): %v", err)
	}
	idxOK := false
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		if ix.Name() == "idx_status_time" {
			if unique {
				t.Fatalf("idx_status_time must be a non-unique secondary index: %+v", ix)
			}
			idxOK = true
		}
	}
	if !idxOK {
		t.Fatalf("idx_status_time secondary index not found among %v", idxs)
	}

	// Defaults + decimal round-trip: a row with only name/type/value/min_price/
	// scene/target set gets the v11 defaults (status=1, total=received=used=0,
	// per_user=1, scene/type as inserted) and the decimal columns round-trip the
	// DECIMAL(10,2) value exactly.
	if err := db.Exec(
		`INSERT INTO coupon (name, type, value, min_price, scene, target)
		 VALUES ('满100减50', 'amount', '50.00', '100.00', 'all', '{"groups":[3,4]}')`).Error; err != nil {
		t.Fatalf("insert probe row: %v", err)
	}
	var got struct {
		Status   int8
		Type     string
		Scene    string
		Total    int64
		Received int64
		Used     int64
		PerUser  int
	}
	if err := db.Table("coupon").
		Select("status, type, scene, total, received, used, per_user").
		Where("name = '满100减50'").Take(&got).Error; err != nil {
		t.Fatalf("read probe row: %v", err)
	}
	if got.Status != 1 || got.Type != "amount" || got.Scene != "all" ||
		got.Total != 0 || got.Received != 0 || got.Used != 0 || got.PerUser != 1 {
		t.Fatalf("coupon defaults drifted: status=%d type=%s scene=%s total=%d received=%d used=%d per_user=%d, want 1/amount/all/0/0/0/1",
			got.Status, got.Type, got.Scene, got.Total, got.Received, got.Used, got.PerUser)
	}

	var val struct {
		Value    string
		MinPrice string
	}
	if err := db.Table("coupon").
		Select("CAST(value AS CHAR) AS value, CAST(min_price AS CHAR) AS min_price").
		Where("name = '满100减50'").Take(&val).Error; err != nil {
		t.Fatalf("read decimal probe: %v", err)
	}
	if val.Value != "50.00" || val.MinPrice != "100.00" {
		t.Fatalf("coupon decimal round-trip drifted: value=%s min_price=%s, want 50.00/100.00", val.Value, val.MinPrice)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left coupon created but no ledger row must self-heal on
// the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(couponUp[0]).Error; err != nil {
		t.Fatalf("partial create coupon: %v", err)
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

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
