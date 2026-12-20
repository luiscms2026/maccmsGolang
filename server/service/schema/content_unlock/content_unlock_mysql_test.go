package content_unlock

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and unique-key assertions"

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
	name := fmt.Sprintf("mgo_content_unlock_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndUniqueKey is the D09 content_unlock schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates the table, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, the merged final shape (sid/nid present) holds against
// the live schema, and the 6-column UNIQUE KEY uk_user_content both exists in
// the live metadata and is enforced.
func TestEmptyDBApplyReplayAndUniqueKey(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("content_unlock") {
		t.Fatal("content_unlock table missing after first Up")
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

	// Restart: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	n3, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("restart Up: %v", err)
	}
	if n3 != 0 {
		t.Fatalf("restart Up applied = %d, want 0", n3)
	}
	fp3, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after restart: %v", err)
	}
	if fp1 != fp3 {
		t.Fatalf("restart drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}

	// Merged-ALTER fidelity: content_unlock carries the 20261001010001 sid/nid
	// columns and the 6-column uk_user_content unique key.
	cols, err := db.Migrator().ColumnTypes("content_unlock")
	if err != nil {
		t.Fatalf("ColumnTypes(content_unlock): %v", err)
	}
	for _, want := range []string{"id", "user_id", "mid", "dimension", "target_id", "sid", "nid", "points", "created_at"} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("content_unlock.%s column missing (ALTER not merged): %v", want, colNames(cols))
		}
	}
	// v11 facts: no deleted_at / updated_at soft columns.
	for _, absent := range []string{"deleted_at", "updated_at"} {
		if _, ok := findColumn(cols, absent); ok {
			t.Fatalf("content_unlock must not carry %s (v11 has none): %v", absent, colNames(cols))
		}
	}

	// Unique-key verification: uk_user_content exists in the live metadata and
	// is UNIQUE, covering exactly the six coordinate columns.
	idxs, err := db.Migrator().GetIndexes("content_unlock")
	if err != nil {
		t.Fatalf("GetIndexes(content_unlock): %v", err)
	}
	found := false
	for _, ix := range idxs {
		if ix.Name() == "uk_user_content" {
			unique, _ := ix.Unique()
			if !unique {
				t.Fatalf("uk_user_content is not unique: %+v", ix)
			}
			got := ix.Columns()
			if len(got) != 6 ||
				!strings.EqualFold(got[0], "user_id") ||
				!strings.EqualFold(got[1], "mid") ||
				!strings.EqualFold(got[2], "dimension") ||
				!strings.EqualFold(got[3], "target_id") ||
				!strings.EqualFold(got[4], "sid") ||
				!strings.EqualFold(got[5], "nid") {
				t.Fatalf("uk_user_content columns = %v, want the 6-coordinate tuple", got)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("uk_user_content index not found among %v", idxs)
	}

	// Enforce at the DB level: a duplicate (user_id, mid, dimension, target_id,
	// sid, nid) insert is rejected as MySQL 1062 (gorm.ErrDuplicatedKey); the
	// same user buying a different coordinate (different nid) is allowed.
	dupCases := []struct {
		name string
		seed string
		dup  string
	}{
		{
			"uk_user_content duplicate coordinate",
			`INSERT INTO content_unlock (user_id, mid, dimension, target_id, sid, nid, points) VALUES (7, 'vod', 'view', 1, 0, 0, 100)`,
			`INSERT INTO content_unlock (user_id, mid, dimension, target_id, sid, nid, points) VALUES (7, 'vod', 'view', 1, 0, 0, 100)`,
		},
	}
	for _, tc := range dupCases {
		if err := db.Exec(tc.seed).Error; err != nil {
			t.Fatalf("%s seed: %v", tc.name, err)
		}
		dupErr := db.Exec(tc.dup).Error
		if dupErr == nil {
			t.Fatalf("%s: duplicate insert succeeded, want MySQL 1062 (unique key not enforced)", tc.name)
		}
		if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
			t.Fatalf("%s: duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", tc.name, dupErr)
		}
	}

	// Different coordinate (nid=1) is a distinct row — the 6-column UK keeps
	// per-episode purchases from colliding with the whole-content (0,0) row.
	if err := db.Exec(`INSERT INTO content_unlock (user_id, mid, dimension, target_id, sid, nid, points) VALUES (7, 'vod', 'view', 1, 1, 1, 100)`).Error; err != nil {
		t.Fatalf("distinct coordinate insert failed: %v (6-column UK too narrow)", err)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the content_unlock table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the version is recorded, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the create statement but before the ledger record.
	if err := db.Exec(contentUnlockUp[0]).Error; err != nil {
		t.Fatalf("partial create content_unlock: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals.
	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovery Up applied = %d, want 1", n)
	}
	if !db.Migrator().HasTable("content_unlock") {
		t.Fatal("content_unlock table missing after self-heal")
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

func colNames(cols []gorm.ColumnType) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name())
	}
	return out
}

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
