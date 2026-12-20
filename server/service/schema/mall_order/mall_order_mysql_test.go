package mall_order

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
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and index assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/card's card_mysql_test.go).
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
	name := fmt.Sprintf("mgo_mall_order_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndShape is the D09 mall_order schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates mall_order, a second Up (and a fresh Service —
// the restart equivalent) applies nothing and does not drift the schema
// fingerprint, the v11 shape (all 13 columns, no soft-delete column) holds
// against the live schema, the three non-unique indexes are present and NO
// unique key exists (v11 无业务 UK), the quantity/status defaults are enforced,
// a full JSON row inserts cleanly with a bigint auto-increment id, and
// RollbackLast drops the table so a subsequent Up replays it.
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single mall_order migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("mall_order") {
		t.Fatal("mall_order table missing after first Up")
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

	// v11 base-shape fidelity: every column is present.
	cols, err := db.Migrator().ColumnTypes("mall_order")
	if err != nil {
		t.Fatalf("ColumnTypes(mall_order): %v", err)
	}
	for _, want := range []string{"id", "user_id", "goods_id", "goods_name", "goods_type", "points", "quantity", "status", "snapshot", "delivery", "remarks", "completed_at", "created_at"} {
		if _, ok := findColumn(cols, want); !ok {
			t.Fatalf("mall_order.%s column missing: %v", want, colNames(cols))
		}
	}

	// Negative (反例): no soft-delete column and no business unique key —
	// domains/09-trade.md §B states mall_order has no deleted_at and 无业务 UK.
	if _, ok := findColumn(cols, "deleted_at"); ok {
		t.Fatalf("mall_order unexpectedly has soft-delete column deleted_at: %v", colNames(cols))
	}

	idxs, err := db.Migrator().GetIndexes("mall_order")
	if err != nil {
		t.Fatalf("GetIndexes(mall_order): %v", err)
	}
	ordinary := map[string]bool{}
	primary := map[string]bool{}
	unique := map[string]bool{}
	for _, ix := range idxs {
		u, _ := ix.Unique()
		p, _ := ix.PrimaryKey()
		switch {
		case p:
			primary[ix.Name()] = true
		case u:
			unique[ix.Name()] = true
		default:
			ordinary[ix.Name()] = true
		}
	}
	for _, want := range []string{"idx_user_time", "idx_goods", "idx_status_time"} {
		if !ordinary[want] {
			t.Fatalf("index %s missing or not a plain (non-unique) index: %v", want, idxs)
		}
	}
	if len(unique) != 0 {
		t.Fatalf("mall_order must have no UNIQUE key (v11 无业务 UK), got %v", unique)
	}

	// Defaults: quantity defaults to 1, status defaults to 0 (the v11 column
	// defaults), so a minimal insert that omits both lands on the documented
	// pending/quantity-1 values.
	if err := db.Exec(
		`INSERT INTO mall_order (user_id, goods_id, goods_name, goods_type, points, remarks, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		1, 1, "月卡", "vip", 100, "", "2026-12-20 00:00:00",
	).Error; err != nil {
		t.Fatalf("minimal insert: %v", err)
	}
	var minRow struct {
		ID       int64 `gorm:"column:id"`
		Quantity int   `gorm:"column:quantity"`
		Status   int8  `gorm:"column:status"`
	}
	if err := db.Table("mall_order").Order("id DESC").Limit(1).Scan(&minRow).Error; err != nil {
		t.Fatalf("read minimal row: %v", err)
	}
	if minRow.Quantity != 1 {
		t.Fatalf("quantity default = %d, want 1", minRow.Quantity)
	}
	if minRow.Status != 0 {
		t.Fatalf("status default = %d, want 0", minRow.Status)
	}

	// Positive: a full row (JSON snapshot/delivery, all columns) inserts
	// cleanly with a bigint auto-increment id.
	if err := db.Exec(
		`INSERT INTO mall_order
		 (user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, delivery, remarks, completed_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		2, 3, "视频会员月卡", "vip", 1000, 2, 1,
		`{"name":"视频会员月卡","type":"vip","points":1000}`,
		`{"type":"vip","days":30}`,
		"", "2026-12-20 00:00:05", "2026-12-20 00:00:00",
	).Error; err != nil {
		t.Fatalf("positive insert: %v", err)
	}

	// Rollback: RollbackLast drops the table and its version record; a subsequent
	// Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("mall_order") {
		t.Fatal("mall_order table still present after RollbackLast")
	}
	n4, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n4 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n4)
	}
	if !db.Migrator().HasTable("mall_order") {
		t.Fatal("mall_order table not recreated after rollback + Up")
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
