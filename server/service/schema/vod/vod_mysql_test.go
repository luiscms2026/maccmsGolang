package vod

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
// set and unreachable, per the anti-empty-run convention (same as
// integration/ledger and integration/vodentity).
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
	name := fmt.Sprintf("mgo_vod_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndUniqueKeys is the D02 schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates all fifteen tables, a second Up applies nothing
// and does not drift the schema fingerprint, and the unique keys both exist in
// the live metadata and are enforced (duplicate inserts rejected as 1062).
func TestEmptyDBApplyReplayAndUniqueKeys(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies all four migrations.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 4 {
		t.Fatalf("first Up applied = %d, want 4", n1)
	}
	for _, tbl := range tableNames {
		if !db.Migrator().HasTable(tbl) {
			t.Fatalf("table %s missing after first Up", tbl)
		}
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

	// Merged-ALTER and JSON-NULL fidelity checks against the live schema.
	cols, err := db.Migrator().ColumnTypes("vod_play_fail")
	if err != nil {
		t.Fatalf("ColumnTypes(vod_play_fail): %v", err)
	}
	if !hasColumn(cols, "status") {
		t.Fatalf("vod_play_fail.status column missing (20260918001101 ALTER not merged): %v", colNames(cols))
	}
	vodCols, err := db.Migrator().ColumnTypes("vod")
	if err != nil {
		t.Fatalf("ColumnTypes(vod): %v", err)
	}
	picShot, ok := findColumn(vodCols, "pic_screenshot")
	if !ok {
		t.Fatalf("vod.pic_screenshot column missing")
	}
	nullable, _ := picShot.Nullable()
	if !nullable {
		t.Fatalf("vod.pic_screenshot not nullable: %+v", picShot)
	}

	// Unique-key verification: each UK exists in the live metadata and is UNIQUE.
	uniqueKeys := map[string]string{
		"player":          "uk_code",
		"play_server":     "uk_code",
		"downloader":      "uk_code",
		"vod_person":      "uk_vod_role_name",
		"vod_play_source": "uk_vod_sid",
		"vod_play_url":    "uk_vod_sid_nid",
		"vod_down_source": "uk_vod_sid",
		"vod_down_url":    "uk_vod_sid_nid",
		"vod_plot":        "uk_vod_nid",
		"vod_play_fail":   "uk_vod_sid_nid",
	}
	for tbl, uk := range uniqueKeys {
		idxs, err := db.Migrator().GetIndexes(tbl)
		if err != nil {
			t.Fatalf("GetIndexes(%s): %v", tbl, err)
		}
		found := false
		for _, ix := range idxs {
			if ix.Name() == uk {
				unique, _ := ix.Unique()
				if !unique {
					t.Fatalf("%s.%s is not unique: %+v", tbl, uk, ix)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("%s.%s index not found among %v", tbl, uk, idxs)
		}
	}

	// Enforce at the DB level: representative duplicate inserts are rejected as
	// MySQL 1062 (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	dupCases := []struct {
		name string
		seed string
		dup  string
	}{
		{"player uk_code", `INSERT INTO player (code, name) VALUES ('probe-code', 'n')`, `INSERT INTO player (code, name) VALUES ('probe-code', 'dup')`},
		{"vod_person uk_vod_role_name", `INSERT INTO vod_person (vod_id, role, name) VALUES (1, 1, 'probe')`, `INSERT INTO vod_person (vod_id, role, name) VALUES (1, 1, 'probe')`},
		{"vod_play_source uk_vod_sid", `INSERT INTO vod_play_source (vod_id, sid) VALUES (1, 1)`, `INSERT INTO vod_play_source (vod_id, sid) VALUES (1, 1)`},
		{"vod_play_url uk_vod_sid_nid", `INSERT INTO vod_play_url (vod_id, source_id, sid, nid) VALUES (1, 1, 1, 1)`, `INSERT INTO vod_play_url (vod_id, source_id, sid, nid) VALUES (1, 1, 1, 1)`},
		{"vod_down_source uk_vod_sid", `INSERT INTO vod_down_source (vod_id, sid) VALUES (1, 1)`, `INSERT INTO vod_down_source (vod_id, sid) VALUES (1, 1)`},
		{"vod_down_url uk_vod_sid_nid", `INSERT INTO vod_down_url (vod_id, source_id, sid, nid) VALUES (1, 1, 1, 1)`, `INSERT INTO vod_down_url (vod_id, source_id, sid, nid) VALUES (1, 1, 1, 1)`},
		{"vod_plot uk_vod_nid", `INSERT INTO vod_plot (vod_id, nid) VALUES (1, 1)`, `INSERT INTO vod_plot (vod_id, nid) VALUES (1, 1)`},
		{"vod_play_fail uk_vod_sid_nid", `INSERT INTO vod_play_fail (vod_id, sid, nid) VALUES (1, 1, 1)`, `INSERT INTO vod_play_fail (vod_id, sid, nid) VALUES (1, 1, 1)`},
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
}

func colNames(cols []gorm.ColumnType) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name())
	}
	return out
}

func hasColumn(cols []gorm.ColumnType, name string) bool {
	_, ok := findColumn(cols, name)
	return ok
}

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
