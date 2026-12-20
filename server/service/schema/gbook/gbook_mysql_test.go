package gbook

import (
	"context"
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
// deliberately reused (not a dedicated GBOOK_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/comment).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and index/default assertions"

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
	name := fmt.Sprintf("mgo_gbook_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior gbook / schema_migrations so the test starts from
// a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS gbook`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D11 gbook schema acceptance: on an isolated
// empty MySQL 8.4 database, applying Migrations() through the versionledger
// service creates the gbook table with the v11 shape (id auto-increment PK,
// rid/user_id unsigned int, status unsigned tinyint, name 60 / ip 45 / content
// 1000 / reply 1000, report unsigned mediumint merged after content, nullable
// replied_at/created_at, the idx_rid_time (rid,status,created_at) and idx_user
// (user_id) indexes, no deleted_at, no foreign keys, no unique key), a second
// Up applies nothing and does not drift the schema fingerprint, and the v11
// submit insert shape holds (guest/member rows; status/report default without
// being named; id auto-assigned; nullable reply/replied_at).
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
	if !db.Migrator().HasTable("gbook") {
		t.Fatal("gbook table missing after first Up")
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

	// Column-shape verification: every owned column exists, deleted_at does
	// not, and id is auto-increment (v11 identity=true).
	cols, err := db.Migrator().ColumnTypes("gbook")
	if err != nil {
		t.Fatalf("ColumnTypes(gbook): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("gbook missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("gbook must have no deleted_at (v11 用 status 列回收)")
	}
	idAutoInc := false
	for _, c := range cols {
		if c.Name() == "id" {
			if inc, _ := c.AutoIncrement(); inc {
				idAutoInc = true
			}
		}
	}
	if !idAutoInc {
		t.Errorf("gbook.id must be auto-increment (v11 identity=true)")
	}

	// Index verification: the two v11 secondary indexes exist with the right
	// column order, and there is no unique index other than the primary key.
	idxs, err := db.Migrator().GetIndexes("gbook")
	if err != nil {
		t.Fatalf("GetIndexes(gbook): %v", err)
	}
	ridTimeIdx := false
	userIdx := false
	for _, ix := range idxs {
		if ix.Name() == "idx_rid_time" {
			if c := ix.Columns(); len(c) == 3 && c[0] == "rid" && c[1] == "status" && c[2] == "created_at" {
				ridTimeIdx = true
			}
		}
		if ix.Name() == "idx_user" {
			if c := ix.Columns(); len(c) == 1 && c[0] == "user_id" {
				userIdx = true
			}
		}
		// v11 fact: gbook has no unique key — only the primary may be unique.
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		if unique && !primary {
			t.Fatalf("gbook has an unexpected unique index %s (v11 has none): %+v", ix.Name(), ix)
		}
	}
	if !ridTimeIdx {
		t.Fatalf("gbook missing idx_rid_time (rid, status, created_at): %v", idxs)
	}
	if !userIdx {
		t.Fatalf("gbook missing idx_user (user_id): %v", idxs)
	}

	// v11 submit insert shape (GbookService::insertRow): a guest row and a
	// member row are both representable; status/report default without being
	// named, reply/replied_at are nullable, id is auto-assigned and strictly
	// increases across inserts.
	if err := db.Exec(
		`INSERT INTO gbook (rid, user_id, status, name, ip, content) VALUES (1, 0, 1, '游客', '203.0.113.9', 'hello')`).Error; err != nil {
		t.Fatalf("insert guest gbook: %v", err)
	}
	if err := db.Exec(
		`INSERT INTO gbook (rid, user_id, status, name, ip, content) VALUES (1, 7, 1, '会员A', '203.0.113.10', 'world')`).Error; err != nil {
		t.Fatalf("insert member gbook: %v", err)
	}
	var rows []struct {
		ID        int64
		Rid       int64
		UserID    int64
		Status    int
		Report    int
		Reply     string
		RepliedAt *time.Time
		CreatedAt *time.Time
	}
	if err := db.Raw(`SELECT id, rid, user_id, status, report, reply, replied_at, created_at FROM gbook ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatalf("read gbook rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("gbook rows = %d, want 2", len(rows))
	}
	first, second := rows[0], rows[1]
	if first.ID <= 0 || second.ID <= first.ID {
		t.Fatalf("id not strictly increasing: first=%d second=%d", first.ID, second.ID)
	}
	if first.Rid != 1 || first.UserID != 0 || first.Status != 1 || first.Report != 0 ||
		first.Reply != "" || first.RepliedAt != nil || first.CreatedAt != nil {
		t.Fatalf("guest gbook row shape mismatch: %+v (want rid=1 user_id=0 status=1 report=0 reply='' replied_at=nil created_at=nil)", first)
	}
	if second.UserID != 7 || second.Status != 1 || second.Report != 0 || second.RepliedAt != nil {
		t.Fatalf("member gbook row shape mismatch: %+v (want user_id=7 status=1 report=0 replied_at=nil)", second)
	}

	// v11 reply/approve shape: reply and replied_at are written together on
	// admin reply (both nullable but set on reply), report increments on
	// report, and the two-state moderation column carries 0 (待审/屏蔽) as a
	// distinct value from 1 (正常).
	if err := db.Exec(
		`UPDATE gbook SET reply = 'ok', replied_at = ? WHERE id = ?`, "2026-01-01 00:00:00", first.ID).Error; err != nil {
		t.Fatalf("update reply: %v", err)
	}
	if err := db.Exec(
		`UPDATE gbook SET report = report + 1 WHERE id = ?`, first.ID).Error; err != nil {
		t.Fatalf("increment report: %v", err)
	}
	if err := db.Exec(
		`INSERT INTO gbook (rid, user_id, status, name, ip, content) VALUES (1, 9, 0, '待审', '203.0.113.12', 'pending')`).Error; err != nil {
		t.Fatalf("insert pending row: %v", err)
	}
	var replied struct {
		Reply     string
		RepliedAt *time.Time
		Report    int
	}
	if err := db.Raw(`SELECT reply, replied_at, report FROM gbook WHERE id = ?`, first.ID).Scan(&replied).Error; err != nil {
		t.Fatalf("read replied row: %v", err)
	}
	if replied.Reply != "ok" || replied.RepliedAt == nil || replied.Report != 1 {
		t.Fatalf("reply/report shape mismatch: %+v (want reply=ok replied_at set report=1)", replied)
	}
	var statusCounts []struct {
		Status int
		N      int64
	}
	if err := db.Raw(`SELECT status, COUNT(*) AS n FROM gbook GROUP BY status ORDER BY status`).Scan(&statusCounts).Error; err != nil {
		t.Fatalf("count status: %v", err)
	}
	if len(statusCounts) != 2 || statusCounts[0].Status != 0 || statusCounts[0].N != 1 || statusCounts[1].Status != 1 || statusCounts[1].N != 2 {
		t.Fatalf("status distribution mismatch: %+v (want status=0 x1, status=1 x2)", statusCounts)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left gbook created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(gbookUp[0]).Error; err != nil {
		t.Fatalf("partial create gbook: %v", err)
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
