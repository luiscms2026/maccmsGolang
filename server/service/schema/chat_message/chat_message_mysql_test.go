package chatmessage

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
// deliberately reused (not a dedicated CHATMESSAGE_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/aimemberimage).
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
	name := fmt.Sprintf("mgo_chatmessage_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior chat_message / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS chat_message`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D11 chat_message schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the chat_message table with the v11 shape
// (id auto-increment PK, vod_id/user_id unsigned int, user_name 30 / content
// 500 / ip 45, status default 1, report default 0, created_at nullable, the
// idx_room_id (vod_id,id) and idx_user_time (user_id,created_at) indexes, no
// deleted_at, no foreign keys), a second Up applies nothing and does not drift
// the schema fingerprint, and the v11 send insert shape holds (status/report
// default without being named, id auto-assigned).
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
	if !db.Migrator().HasTable("chat_message") {
		t.Fatal("chat_message table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("chat_message")
	if err != nil {
		t.Fatalf("ColumnTypes(chat_message): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("chat_message missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("chat_message must have no deleted_at (v11 用 status 列回收)")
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
		t.Errorf("chat_message.id must be auto-increment (v11 identity=true)")
	}

	// Index verification: the two v11 secondary indexes exist with the right
	// column order.
	idxs, err := db.Migrator().GetIndexes("chat_message")
	if err != nil {
		t.Fatalf("GetIndexes(chat_message): %v", err)
	}
	roomIdx := false
	userTimeIdx := false
	for _, ix := range idxs {
		if ix.Name() == "idx_room_id" {
			if c := ix.Columns(); len(c) == 2 && c[0] == "vod_id" && c[1] == "id" {
				roomIdx = true
			}
		}
		if ix.Name() == "idx_user_time" {
			if c := ix.Columns(); len(c) == 2 && c[0] == "user_id" && c[1] == "created_at" {
				userTimeIdx = true
			}
		}
	}
	if !roomIdx {
		t.Fatalf("chat_message missing idx_room_id (vod_id, id): %v", idxs)
	}
	if !userTimeIdx {
		t.Fatalf("chat_message missing idx_user_time (user_id, created_at): %v", idxs)
	}

	// v11 send insert shape (ChatroomService::send): only vod_id/user_id/
	// user_name/content/ip are named; status defaults to 1 (no pre-submit
	// review), report defaults to 0, created_at is left NULL, id is
	// auto-assigned and strictly increases across sends.
	if err := db.Exec(
		`INSERT INTO chat_message (vod_id, user_id, user_name, content, ip) VALUES (1001, 7, '会员A', 'hello', '203.0.113.9')`).Error; err != nil {
		t.Fatalf("insert send row: %v", err)
	}
	if err := db.Exec(
		`INSERT INTO chat_message (vod_id, user_id, user_name, content, ip) VALUES (1001, 0, '游客', 'world', '203.0.113.10')`).Error; err != nil {
		t.Fatalf("insert guest send row: %v", err)
	}
	var rows []struct {
		ID        int64
		VodID     int64
		UserID    int64
		Status    int
		Report    int
		CreatedAt *time.Time
	}
	if err := db.Raw(`SELECT id, vod_id, user_id, status, report, created_at FROM chat_message ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatalf("read chat_message rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("chat_message rows = %d, want 2", len(rows))
	}
	first, second := rows[0], rows[1]
	if first.ID <= 0 || second.ID <= first.ID {
		t.Fatalf("id not strictly increasing: first=%d second=%d", first.ID, second.ID)
	}
	if first.VodID != 1001 || first.UserID != 7 || first.Status != 1 || first.Report != 0 || first.CreatedAt != nil {
		t.Fatalf("first send row shape mismatch: %+v (want vod_id=1001 user_id=7 status=1 report=0 created_at=nil)", first)
	}
	if second.UserID != 0 || second.Status != 1 || second.Report != 0 {
		t.Fatalf("guest send row shape mismatch: %+v (want user_id=0 status=1 report=0)", second)
	}

	// Negative branch of the two-state moderation column: a blocked row
	// (status=0) is representable and distinct from a normal row (status=1) —
	// the column is the single source of truth for the 屏蔽/正常 state.
	if err := db.Exec(
		`INSERT INTO chat_message (vod_id, user_id, user_name, content, ip, status) VALUES (1001, 8, '被屏蔽', 'spam', '203.0.113.11', 0)`).Error; err != nil {
		t.Fatalf("insert blocked row: %v", err)
	}
	var statusCounts []struct {
		Status int
		N      int64
	}
	if err := db.Raw(`SELECT status, COUNT(*) AS n FROM chat_message GROUP BY status ORDER BY status`).Scan(&statusCounts).Error; err != nil {
		t.Fatalf("count status: %v", err)
	}
	if len(statusCounts) != 2 || statusCounts[0].Status != 0 || statusCounts[0].N != 1 || statusCounts[1].Status != 1 || statusCounts[1].N != 2 {
		t.Fatalf("status distribution mismatch: %+v (want status=0 x1, status=1 x2)", statusCounts)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left chat_message created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(chatMessageUp[0]).Error; err != nil {
		t.Fatalf("partial create chat_message: %v", err)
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
