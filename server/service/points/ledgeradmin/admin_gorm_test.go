package ledgeradmin

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic `user` + `points_log` schema this test
// touches, mirroring the v11 shapes (points_log carries the raw `type` column
// used to derive a migrated v10 commission row's level).
var schemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		points INTEGER NOT NULL DEFAULT 0,
		points_froze INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE points_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		peer_uid INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 1,
		points INTEGER NOT NULL DEFAULT 0,
		biz_type TEXT NOT NULL DEFAULT '',
		biz_id TEXT NOT NULL DEFAULT '',
		idempotency_key TEXT,
		remarks TEXT NOT NULL DEFAULT '',
		balance_after INTEGER NOT NULL DEFAULT 0,
		created_at TEXT
	)`,
}

// openGormDB opens a temp-file SQLite database with the synthetic schema.
func openGormDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ledgeradmin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedUser(t *testing.T, db *gorm.DB, id, points int64) {
	t.Helper()
	if err := db.Exec("INSERT INTO user (id, points, points_froze) VALUES (?, ?, 0)", id, points).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func userPoints(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var pts int64
	if err := db.Raw("SELECT points FROM user WHERE id = ?", id).Row().Scan(&pts); err != nil {
		t.Fatalf("userPoints(%d): %v", id, err)
	}
	return pts
}

func insertLedgerRow(t *testing.T, db *gorm.DB, id, uid int64, bizType, bizID, remark, createdAt string, typeCol int) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO points_log (id, user_id, peer_uid, type, points, biz_type, biz_id, remarks, balance_after, created_at) VALUES (?, ?, 0, ?, 5, ?, ?, ?, 5, ?)",
		id, uid, typeCol, bizType, bizID, remark, createdAt,
	).Error; err != nil {
		t.Fatalf("insert ledger row %d: %v", id, err)
	}
}

func countPointsLog(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM points_log").Row().Scan(&n); err != nil {
		t.Fatalf("count points_log: %v", err)
	}
	return n
}

// TestGormStoreListFilters drives the GORM adapter against real SQLite: the
// user_id / biz_type / date-range / commission_level filters are all pushed to
// SQL and the total/items reflect them.
func TestGormStoreListFilters(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 100)
	seedUser(t, db, 2, 100)

	insertLedgerRow(t, db, 1, 1, ledger.BizSignIn, "", "", "2026-12-17 09:00:00", 1)
	insertLedgerRow(t, db, 2, 2, ledger.BizSignIn, "", "", "2026-12-17 10:00:00", 1)
	insertLedgerRow(t, db, 3, 1, ledger.BizInviteCommission, "", "2级分销佣金：来自会员#5消费100积分", "2026-12-17 11:00:00", 1)
	insertLedgerRow(t, db, 4, 1, ledger.BizSignIn, "", "", "2026-12-18 09:00:00", 1)

	store := NewGormStore(db)

	// user_id filter.
	items, total, err := store.ListLedger(ctx, Filter{UserID: int64p(1), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("user_id filter: %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("user_id=1: total=%d items=%d, want 3/3", total, len(items))
	}
	for _, it := range items {
		if it.UserID != 1 {
			t.Fatalf("user_id filter leaked uid %d", it.UserID)
		}
	}

	// biz_type filter.
	items, total, err = store.ListLedger(ctx, Filter{BizType: ledger.BizSignIn, Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("biz_type filter: %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("biz_type=sign_in: total=%d items=%d, want 3/3", total, len(items))
	}

	// date range filter.
	items, total, err = store.ListLedger(ctx, Filter{StartDate: "2026-12-17", EndDate: "2026-12-17", Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("date filter: %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("date range: total=%d items=%d, want 3/3", total, len(items))
	}

	// commission_level filter.
	items, total, err = store.ListLedger(ctx, Filter{CommissionLevel: lvl(2), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("commission_level filter: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != 3 {
		t.Fatalf("commission_level=2: total=%d items=%v, want only id 3", total, items)
	}
}

// TestGormStoreListCommissionLevelMigratedRow locks the migrated v10
// commission-level SQL: a biz_id prefixed v10:plog: with type=3+level matches
// the requested level even though remarks carries v10 text.
func TestGormStoreListCommissionLevelMigratedRow(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 100)

	insertLedgerRow(t, db, 1, 1, ledger.BizInviteCommission, "v10:plog:42", "v10 raw text", "2026-12-17 09:00:00", 6) // level 3
	insertLedgerRow(t, db, 2, 1, ledger.BizInviteCommission, "", "1级分销佣金：来自会员#5消费100积分", "2026-12-17 10:00:00", 1)

	store := NewGormStore(db)

	items, total, err := store.ListLedger(ctx, Filter{CommissionLevel: lvl(3), Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("commission_level=3: %v", err)
	}
	if total != 1 || items[0].ID != 1 || items[0].CommissionLevel == nil || *items[0].CommissionLevel != 3 {
		t.Fatalf("commission_level=3: total=%d items=%v, want id 1 with level 3", total, items)
	}
}

// TestGormStoreListPagination locks id-desc ordering and page/per_page slicing
// at the SQL level.
func TestGormStoreListPagination(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 100)
	for i := int64(1); i <= 5; i++ {
		insertLedgerRow(t, db, i, 1, ledger.BizSignIn, "", "", "2026-12-17 09:00:00", 1)
	}
	store := NewGormStore(db)

	items, total, err := store.ListLedger(ctx, Filter{Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("ListLedger: %v", err)
	}
	if total != 5 || len(items) != 2 || items[0].ID != 3 || items[1].ID != 2 {
		t.Fatalf("page 2: total=%d items=%v, want total 5, ids [3,2]", total, items)
	}
}

// TestGormStoreDeleteLeavesBalanceUntouched is the KEY acceptance 「删除流水后
// 余额不变」 at the SQL level: deleting points_log rows leaves the user table's
// points column exactly as it was.
func TestGormStoreDeleteLeavesBalanceUntouched(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 100)
	seedUser(t, db, 2, 250)
	for i := int64(1); i <= 4; i++ {
		uid := int64(1)
		if i == 4 {
			uid = 2
		}
		insertLedgerRow(t, db, i, uid, ledger.BizSignIn, "", "", "2026-12-17 09:00:00", 1)
	}
	store := NewGormStore(db)

	n, err := store.DeleteLedger(ctx, []int64{1, 2, 4, 99})
	if err != nil {
		t.Fatalf("DeleteLedger: %v", err)
	}
	if n != 3 {
		t.Fatalf("deleted = %d, want 3 (id 99 skipped)", n)
	}
	if got := countPointsLog(t, db); got != 1 {
		t.Fatalf("remaining points_log = %d, want 1 (id 3)", got)
	}
	if got := userPoints(t, db, 1); got != 100 {
		t.Fatalf("user 1 points = %d, want unchanged 100", got)
	}
	if got := userPoints(t, db, 2); got != 250 {
		t.Fatalf("user 2 points = %d, want unchanged 250", got)
	}
}

// TestGormStoreDeleteAllRemovesEveryRow locks the delete-all path (both the
// small-table final-batch branch and the multi-batch chunk loop) and that the
// user table is never touched.
func TestGormStoreDeleteAllRemovesEveryRow(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 777)
	// Small table: exercises the final-batch branch.
	for i := int64(1); i <= 7; i++ {
		insertLedgerRow(t, db, i, 1, ledger.BizSignIn, "", "", "2026-12-17 09:00:00", 1)
	}
	store := NewGormStore(db)

	n, err := store.DeleteLedger(ctx, nil)
	if err != nil {
		t.Fatalf("DeleteLedger(all): %v", err)
	}
	if n != 7 {
		t.Fatalf("deleted = %d, want 7", n)
	}
	if got := countPointsLog(t, db); got != 0 {
		t.Fatalf("remaining points_log = %d, want 0", got)
	}
	if got := userPoints(t, db, 1); got != 777 {
		t.Fatalf("points = %d, want unchanged 777", got)
	}
}

// TestGormStoreDeleteAllChunksAcrossBatches seeds more than allChunk rows and
// verifies the chunked delete-all loop removes every one of them.
func TestGormStoreDeleteAllChunksAcrossBatches(t *testing.T) {
	db := openGormDB(t)
	ctx := context.Background()
	seedUser(t, db, 1, 0)

	const total = allChunk + 7
	if err := db.Transaction(func(tx *gorm.DB) error {
		for i := 1; i <= total; i++ {
			if err := tx.Exec(
				"INSERT INTO points_log (user_id, peer_uid, type, points, biz_type, biz_id, remarks, balance_after, created_at) VALUES (1, 0, 1, 5, ?, '', '', 5, '2026-12-17 09:00:00')",
				ledger.BizSignIn,
			).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed %d rows: %v", total, err)
	}

	store := NewGormStore(db)
	n, err := store.DeleteLedger(ctx, nil)
	if err != nil {
		t.Fatalf("DeleteLedger(all, chunked): %v", err)
	}
	if n != total {
		t.Fatalf("deleted = %d, want %d", n, total)
	}
	if got := countPointsLog(t, db); got != 0 {
		t.Fatalf("remaining points_log = %d, want 0", got)
	}
}
