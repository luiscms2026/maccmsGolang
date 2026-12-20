package contentrelation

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
// service/schema/class's class_mysql_test.go).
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
	name := fmt.Sprintf("mgo_content_relation_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndUniqueKey is the D03 content_relation schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates content_relation, a second Up (and
// a fresh Service — the restart equivalent) applies nothing and does not drift
// the schema fingerprint, the v11 shape (seven columns, no timestamps, no
// soft-delete) holds against the live schema, the UNIQUE KEY uk_rel and the
// KEY idx_dst are enforced, the two target forms (ID and name) coexist, a
// duplicate five-tuple is rejected as MySQL 1062, and RollbackLast drops the
// table so a subsequent Up replays it.
func TestEmptyDBApplyReplayAndUniqueKey(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single content_relation migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("content_relation") {
		t.Fatal("content_relation table missing after first Up")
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

	// v11 base-shape fidelity: every base column is present, and the v11
	// "no timestamps / no soft-delete" facts hold (no extra columns).
	cols, err := db.Migrator().ColumnTypes("content_relation")
	if err != nil {
		t.Fatalf("ColumnTypes(content_relation): %v", err)
	}
	for _, want := range []string{"id", "src_mid", "src_id", "dst_mid", "dst_id", "dst_name", "sort"} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("content_relation.%s column missing: %v", want, colNames(cols))
		}
	}
	for _, forbidden := range []string{"created_at", "updated_at", "recycled_at", "deleted_at"} {
		if _, ok := findColumn(cols, forbidden); ok {
			t.Fatalf("content_relation unexpectedly has column %q (v11 has no such column): %v", forbidden, colNames(cols))
		}
	}

	// Index verification: uk_rel is UNIQUE, idx_dst is the only ordinary
	// (non-unique) secondary index (read from live MySQL metadata).
	idxs, err := db.Migrator().GetIndexes("content_relation")
	if err != nil {
		t.Fatalf("GetIndexes(content_relation): %v", err)
	}
	unique := map[string]bool{}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if ix.Name() == "PRIMARY" {
			continue
		}
		if u, _ := ix.Unique(); u {
			unique[ix.Name()] = true
		} else {
			ordinary[ix.Name()] = true
		}
	}
	if !unique["uk_rel"] {
		t.Fatalf("uk_rel missing or not unique among indexes: %v", idxs)
	}
	if !ordinary["idx_dst"] {
		t.Fatalf("idx_dst missing among indexes: %v", idxs)
	}
	if len(ordinary) != 1 {
		t.Fatalf("content_relation has unexpected secondary indexes: %v (v11 has only idx_dst)", idxs)
	}

	// Positive: the two target forms coexist. ID form (dst_id>0, dst_name='')
	// and name form (dst_id=0, dst_name='...') are distinct rows and both
	// insert cleanly (mirrors v11 ContentRelationService::write).
	idForm := `INSERT INTO content_relation (src_mid, src_id, dst_mid, dst_id, dst_name, sort) VALUES (?, ?, ?, ?, ?, ?)`
	if err := db.Exec(idForm, 3, 7, 1, 42, "", 0).Error; err != nil {
		t.Fatalf("ID-form insert: %v", err)
	}
	nameForm := `INSERT INTO content_relation (src_mid, src_id, dst_mid, dst_id, dst_name, sort) VALUES (?, ?, ?, ?, ?, ?)`
	if err := db.Exec(nameForm, 3, 7, 1, 0, "片名", 1).Error; err != nil {
		t.Fatalf("name-form insert: %v", err)
	}

	// Enforce at the DB level: a duplicate five-tuple is rejected as MySQL
	// 1062 (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	dupErr := db.Exec(idForm, 3, 7, 1, 42, "", 9).Error
	if dupErr == nil {
		t.Fatal("duplicate (src_mid,src_id,dst_mid,dst_id,dst_name) insert succeeded, want MySQL 1062 (uk_rel not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Negative: src_mid is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO content_relation (src_mid, src_id, dst_mid) VALUES (NULL, 1, 1)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL src_mid insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("content_relation") {
		t.Fatal("content_relation table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("content_relation") {
		t.Fatal("content_relation table not recreated after rollback + Up")
	}
	fp4, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp4 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp4)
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
