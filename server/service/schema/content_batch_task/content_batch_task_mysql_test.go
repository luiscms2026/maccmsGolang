package content_batch_task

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and column-shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/collect's collect_mysql_test.go and service/schema/card).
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
	name := fmt.Sprintf("mgo_cbt_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndColumnShape is the D02 content_batch_task schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates content_batch_task, a second Up
// (and a fresh Service — the restart equivalent) applies nothing and does not
// drift the schema fingerprint, the v11 column shape (13 columns, exact types,
// no soft-delete column) holds against the live schema, the ordinary
// idx_resource_status index is present and non-unique, a full row (including
// the JSON request) inserts cleanly, status=4=partial (the playfail.batch
// reuse) is accepted, a NULL request is rejected (JSON NOT NULL), and
// RollbackLast drops the table so a subsequent Up replays it.
func TestEmptyDBApplyReplayAndColumnShape(t *testing.T) {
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
	if !db.Migrator().HasTable("content_batch_task") {
		t.Fatal("content_batch_task table missing after first Up")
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

	// v11 column-shape fidelity: all 13 columns present, and no soft-delete
	// column (this is an append-only task ledger).
	cols, err := db.Migrator().ColumnTypes("content_batch_task")
	if err != nil {
		t.Fatalf("ColumnTypes(content_batch_task): %v", err)
	}
	for _, want := range []string{
		"id", "resource", "status", "request", "matched", "processed",
		"updated", "cursor_id", "error_message", "created_by", "created_at",
		"updated_at", "finished_at",
	} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("content_batch_task.%s column missing: %v", want, colNames(cols))
		}
	}
	if _, ok := findColumn(cols, "deleted_at"); ok {
		t.Fatalf("content_batch_task unexpectedly has a deleted_at column (append-only ledger): %v", colNames(cols))
	}
	if _, ok := findColumn(cols, "recycled_at"); ok {
		t.Fatalf("content_batch_task unexpectedly has a recycled_at column (append-only ledger): %v", colNames(cols))
	}

	// Exact type/width fidelity on the discriminating columns.
	typeAssert := map[string]struct {
		dbType string
		length int64
		hasLen bool
	}{
		"id":            {dbType: "bigint"},
		"resource":      {dbType: "varchar", length: 16, hasLen: true},
		"status":        {dbType: "tinyint"},
		"request":       {dbType: "json"},
		"matched":       {dbType: "int"},
		"processed":     {dbType: "int"},
		"updated":       {dbType: "int"},
		"cursor_id":     {dbType: "bigint"},
		"error_message": {dbType: "varchar", length: 500, hasLen: true},
		"created_by":    {dbType: "int"},
	}
	for col, want := range typeAssert {
		ct, ok := findColumn(cols, col)
		if !ok {
			t.Fatalf("content_batch_task.%s missing for type assertion", col)
		}
		if got := strings.ToLower(ct.DatabaseTypeName()); got != want.dbType {
			t.Errorf("content_batch_task.%s type = %q, want %q", col, got, want.dbType)
		}
		if want.hasLen {
			gotLen, ok := ct.Length()
			if !ok {
				t.Errorf("content_batch_task.%s length unavailable", col)
			} else if gotLen != want.length {
				t.Errorf("content_batch_task.%s length = %d, want %d", col, gotLen, want.length)
			}
		}
	}

	// Index verification: idx_resource_status is present and ordinary (NOT
	// unique) — v11 declares no unique key on this table.
	idxs, err := db.Migrator().GetIndexes("content_batch_task")
	if err != nil {
		t.Fatalf("GetIndexes(content_batch_task): %v", err)
	}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if u, _ := ix.Unique(); !u {
			ordinary[ix.Name()] = true
		}
	}
	if !ordinary["idx_resource_status"] {
		t.Fatalf("idx_resource_status missing or unexpectedly unique among indexes: %v", idxs)
	}

	// Positive: a full queued row (all NOT NULL columns supplied, JSON request)
	// inserts cleanly.
	insert := `INSERT INTO content_batch_task
  (resource, status, request, matched, processed, updated, cursor_id, error_message, created_by, created_at, updated_at, finished_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	requestJSON := `{"filter":{"type_id":1,"status":1},"recycle":true}`
	if err := db.Exec(insert,
		"vod", 0, requestJSON, 1200, 0, 0, 0, nil, 1, "2026-12-20 00:00:00", "2026-12-20 00:00:00", nil,
	).Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}

	// Positive: status=4=partial (the playfail.batch reuse, a code-level state
	// the v11 migration comment does not list) is accepted by TINYINT UNSIGNED.
	if err := db.Exec(insert,
		"playfail", 4, requestJSON, 1, 1, 0, 1, nil, 1, "2026-12-20 00:00:01", "2026-12-20 00:00:01", nil,
	).Error; err != nil {
		t.Fatalf("status=4 partial insert: %v", err)
	}

	// Negative: request is JSON NOT NULL with no default — a NULL insert is
	// rejected by MySQL (column does not accept NULL).
	nullInsert := `INSERT INTO content_batch_task
  (resource, status, request, matched, processed, updated, cursor_id, error_message, created_by, created_at, updated_at, finished_at)
  VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if err := db.Exec(nullInsert,
		"vod", 0, 0, 0, 0, 0, nil, 1, "2026-12-20 00:00:02", "2026-12-20 00:00:02", nil,
	).Error; err == nil {
		t.Fatal("NULL request insert succeeded, want MySQL NOT NULL rejection")
	}

	// Rollback: RollbackLast drops the table and its version record; a subsequent
	// Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("content_batch_task") {
		t.Fatal("content_batch_task table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("content_batch_task") {
		t.Fatal("content_batch_task table not recreated after rollback + Up")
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
