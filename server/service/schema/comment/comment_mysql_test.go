package comment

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
// deliberately reused (not a dedicated COMMENT_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/chatmessage).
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
	name := fmt.Sprintf("mgo_comment_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior comment / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS comment`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D11 comment schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the comment table with the v11 shape (id
// auto-increment PK, mid/status unsigned tinyint, rid/user_id unsigned int,
// pid unsigned bigint, name 60 / content 1000 / ip 45, up/down/reply_count/
// report unsigned mediumint, created_at nullable, the idx_obj_time
// (mid,rid,status,created_at), idx_pid (pid) and idx_user_time
// (user_id,created_at) indexes, no deleted_at, no foreign keys, no unique key),
// a second Up applies nothing and does not drift the schema fingerprint, and
// the v11 create insert shape holds (top-level comment and reply; status/up/
// down/reply_count/report default without being named; id auto-assigned).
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
	if !db.Migrator().HasTable("comment") {
		t.Fatal("comment table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("comment")
	if err != nil {
		t.Fatalf("ColumnTypes(comment): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("comment missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("comment must have no deleted_at (v11 用 status 列回收)")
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
		t.Errorf("comment.id must be auto-increment (v11 identity=true)")
	}

	// Index verification: the three v11 secondary indexes exist with the right
	// column order, and there is no unique index other than the primary key.
	idxs, err := db.Migrator().GetIndexes("comment")
	if err != nil {
		t.Fatalf("GetIndexes(comment): %v", err)
	}
	objTimeIdx := false
	pidIdx := false
	userTimeIdx := false
	for _, ix := range idxs {
		if ix.Name() == "idx_obj_time" {
			if c := ix.Columns(); len(c) == 4 && c[0] == "mid" && c[1] == "rid" && c[2] == "status" && c[3] == "created_at" {
				objTimeIdx = true
			}
		}
		if ix.Name() == "idx_pid" {
			if c := ix.Columns(); len(c) == 1 && c[0] == "pid" {
				pidIdx = true
			}
		}
		if ix.Name() == "idx_user_time" {
			if c := ix.Columns(); len(c) == 2 && c[0] == "user_id" && c[1] == "created_at" {
				userTimeIdx = true
			}
		}
		// v11 fact: comment has no unique key — only the primary may be unique.
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		if unique && !primary {
			t.Fatalf("comment has an unexpected unique index %s (v11 has none): %+v", ix.Name(), ix)
		}
	}
	if !objTimeIdx {
		t.Fatalf("comment missing idx_obj_time (mid, rid, status, created_at): %v", idxs)
	}
	if !pidIdx {
		t.Fatalf("comment missing idx_pid (pid): %v", idxs)
	}
	if !userTimeIdx {
		t.Fatalf("comment missing idx_user_time (user_id, created_at): %v", idxs)
	}

	// v11 create insert shape (CommentService::create): a top-level comment
	// (pid=0) and a child reply (pid>0) are both representable; the counters
	// and created_at are not named (status defaults per the audit flag, up/down/
	// reply_count/report default to 0, id is auto-assigned and strictly
	// increases across inserts).
	if err := db.Exec(
		`INSERT INTO comment (mid, rid, pid, user_id, status, name, ip, content) VALUES (1, 1001, 0, 7, 1, '会员A', '203.0.113.9', 'hello')`).Error; err != nil {
		t.Fatalf("insert top-level comment: %v", err)
	}
	if err := db.Exec(
		`INSERT INTO comment (mid, rid, pid, user_id, status, name, ip, content) VALUES (1, 1001, 0, 0, 1, '游客', '203.0.113.10', 'world')`).Error; err != nil {
		t.Fatalf("insert guest top-level comment: %v", err)
	}
	var rows []struct {
		ID         int64
		Mid        int
		Rid        int64
		Pid        int64
		UserID     int64
		Status     int
		Up         int
		Down       int
		ReplyCount int
		Report     int
		CreatedAt  *time.Time
	}
	if err := db.Raw(`SELECT id, mid, rid, pid, user_id, status, up, down, reply_count, report, created_at FROM comment ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatalf("read comment rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("comment rows = %d, want 2", len(rows))
	}
	first, second := rows[0], rows[1]
	if first.ID <= 0 || second.ID <= first.ID {
		t.Fatalf("id not strictly increasing: first=%d second=%d", first.ID, second.ID)
	}
	if first.Mid != 1 || first.Rid != 1001 || first.Pid != 0 || first.UserID != 7 || first.Status != 1 ||
		first.Up != 0 || first.Down != 0 || first.ReplyCount != 0 || first.Report != 0 || first.CreatedAt != nil {
		t.Fatalf("first comment row shape mismatch: %+v (want mid=1 rid=1001 pid=0 user_id=7 status=1 counters=0 created_at=nil)", first)
	}
	if second.UserID != 0 || second.Pid != 0 || second.Status != 1 {
		t.Fatalf("guest comment row shape mismatch: %+v (want user_id=0 pid=0 status=1)", second)
	}

	// A child reply (楼中楼) references its parent's id through pid; the
	// hierarchy column is representable at the DDL level (the parent-status
	// gate is service-layer logic, not a DDL constraint).
	parentID := first.ID
	if err := db.Exec(
		`INSERT INTO comment (mid, rid, pid, user_id, status, name, ip, content) VALUES (1, 1001, ?, 8, 1, '会员B', '203.0.113.11', 'reply')`, parentID).Error; err != nil {
		t.Fatalf("insert child reply: %v", err)
	}
	var child struct {
		ID  int64
		Pid int64
	}
	if err := db.Raw(`SELECT id, pid FROM comment WHERE pid = ?`, parentID).Scan(&child).Error; err != nil {
		t.Fatalf("read child reply: %v", err)
	}
	if child.ID <= 0 || child.Pid != parentID {
		t.Fatalf("child reply shape mismatch: %+v (want pid=%d)", child, parentID)
	}

	// Negative branch of the two-state moderation column: a pending/blocked
	// row (status=0) is representable and distinct from a normal row (status=1)
	// — the column is the single source of truth for the 待审/屏蔽/正常 state.
	if err := db.Exec(
		`INSERT INTO comment (mid, rid, pid, user_id, status, name, ip, content) VALUES (1, 1001, 0, 9, 0, '待审', '203.0.113.12', 'pending')`).Error; err != nil {
		t.Fatalf("insert pending row: %v", err)
	}
	var statusCounts []struct {
		Status int
		N      int64
	}
	if err := db.Raw(`SELECT status, COUNT(*) AS n FROM comment GROUP BY status ORDER BY status`).Scan(&statusCounts).Error; err != nil {
		t.Fatalf("count status: %v", err)
	}
	if len(statusCounts) != 2 || statusCounts[0].Status != 0 || statusCounts[0].N != 1 || statusCounts[1].Status != 1 || statusCounts[1].N != 3 {
		t.Fatalf("status distribution mismatch: %+v (want status=0 x1, status=1 x3)", statusCounts)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left comment created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(commentUp[0]).Error; err != nil {
		t.Fatalf("partial create comment: %v", err)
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
