package chatmute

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
// deliberately reused (not a dedicated CHATMUTE_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/chat_message).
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
	name := fmt.Sprintf("mgo_chatmute_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior chat_mute / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS chat_mute`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D11 chat_mute schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the chat_mute table with the v11 shape (id
// auto-increment PK, user_id unsigned int, action default 'mute', admin_id
// default 0, minutes/expires_at non-null, created_at nullable, the idx_user_time
// (user_id,created_at) index, no deleted_at, no unique key, no foreign keys), a
// second Up applies nothing and does not drift the schema fingerprint, and the
// v11 mute/unmute insert shape holds (action defaults without being named, id
// auto-assigned, append-only unmute leaves the earlier mute row intact).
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
	if !db.Migrator().HasTable("chat_mute") {
		t.Fatal("chat_mute table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("chat_mute")
	if err != nil {
		t.Fatalf("ColumnTypes(chat_mute): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("chat_mute missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("chat_mute must have no deleted_at (append-only ledger)")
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
		t.Errorf("chat_mute.id must be auto-increment (v11 identity=true)")
	}

	// Index verification: the single v11 secondary index exists with the right
	// column order, and there is no unique key (the same user_id appears on
	// many append-only rows).
	idxs, err := db.Migrator().GetIndexes("chat_mute")
	if err != nil {
		t.Fatalf("GetIndexes(chat_mute): %v", err)
	}
	userTimeIdx := false
	hasUnique := false
	for _, ix := range idxs {
		if ix.Name() == "idx_user_time" {
			if c := ix.Columns(); len(c) == 2 && c[0] == "user_id" && c[1] == "created_at" {
				userTimeIdx = true
			}
		}
		if ix.Name() != "PRIMARY" {
			if u, _ := ix.Unique(); u {
				hasUnique = true
			}
		}
	}
	if !userTimeIdx {
		t.Fatalf("chat_mute missing idx_user_time (user_id, created_at): %v", idxs)
	}
	if hasUnique {
		t.Fatalf("chat_mute must have no unique key (append-only timeline keyed by id): %v", idxs)
	}

	// v11 mute insert shape (ChatroomService::mute): action defaults to 'mute'
	// without being named, id is auto-assigned.
	if err := db.Exec(
		`INSERT INTO chat_mute (user_id, admin_id, minutes, expires_at) VALUES (7, 9, 10, '2026-12-15 22:10:00')`).Error; err != nil {
		t.Fatalf("insert mute row: %v", err)
	}
	// v11 unmute insert shape (ChatroomService::unmute): action='unmute',
	// minutes=0, expires_at=created_at.
	if err := db.Exec(
		`INSERT INTO chat_mute (user_id, action, admin_id, minutes, expires_at, created_at) VALUES (7, 'unmute', 9, 0, '2026-12-15 23:00:00', '2026-12-15 23:00:00')`).Error; err != nil {
		t.Fatalf("insert unmute row: %v", err)
	}
	var rows []struct {
		ID        int64
		UserID    int64
		Action    string
		AdminID   int64
		Minutes   int
		ExpiresAt time.Time
		CreatedAt *time.Time
	}
	if err := db.Raw(`SELECT id, user_id, action, admin_id, minutes, expires_at, created_at FROM chat_mute ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatalf("read chat_mute rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("chat_mute rows = %d, want 2", len(rows))
	}
	first, second := rows[0], rows[1]
	if first.ID <= 0 || second.ID <= first.ID {
		t.Fatalf("id not strictly increasing: first=%d second=%d", first.ID, second.ID)
	}
	if first.Action != "mute" || first.UserID != 7 || first.AdminID != 9 || first.Minutes != 10 || first.CreatedAt != nil {
		t.Fatalf("mute row shape mismatch: %+v (want action=mute user_id=7 admin_id=9 minutes=10 created_at=nil)", first)
	}
	if second.Action != "unmute" || second.Minutes != 0 || !second.ExpiresAt.Equal(second.CreatedAt.UTC()) || second.CreatedAt == nil {
		t.Fatalf("unmute row shape mismatch: %+v (want action=unmute minutes=0 expires_at==created_at)", second)
	}
	// The earlier mute row is left untouched (append-only, never updated/deleted).
	if first.ExpiresAt.Format("2006-01-02 15:04:05") != "2026-12-15 22:10:00" {
		t.Fatalf("mute row expires_at = %v, want the untouched original", first.ExpiresAt)
	}

	// Negative branch of the record-type column: a mute row and an unmute row
	// are distinct values, and the same user_id may appear on both rows (no
	// unique key on user_id).
	var actionCounts []struct {
		Action string
		N      int64
	}
	if err := db.Raw(`SELECT action, COUNT(*) AS n FROM chat_mute GROUP BY action ORDER BY action`).Scan(&actionCounts).Error; err != nil {
		t.Fatalf("count action: %v", err)
	}
	if len(actionCounts) != 2 || actionCounts[0].Action != "mute" || actionCounts[0].N != 1 || actionCounts[1].Action != "unmute" || actionCounts[1].N != 1 {
		t.Fatalf("action distribution mismatch: %+v (want mute x1, unmute x1)", actionCounts)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left chat_mute created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(chatMuteUp[0]).Error; err != nil {
		t.Fatalf("partial create chat_mute: %v", err)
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
