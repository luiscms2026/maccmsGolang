package t23

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture wires the real mall.Service over a SQLite-backed mall.Store and the
// real 18-domain ledger.Service (MemoryStore) through the Record bridge — the
// exact surface an integrator would mount. All data is synthetic; the SQLite
// file lives in t.TempDir().
type fixture struct {
	db        *gorm.DB
	svc       *mall.Service
	ledgerSvc *ledger.Service
	mem       *ledger.MemoryStore
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t23.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	stmts := []string{
		`CREATE TABLE mall_goods (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL DEFAULT 'entity',
			points INTEGER NOT NULL DEFAULT 0,
			stock INTEGER NOT NULL DEFAULT 0,
			status INTEGER NOT NULL DEFAULT 0,
			ext TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE mall_order (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			goods_id INTEGER NOT NULL,
			goods_name TEXT NOT NULL DEFAULT '',
			goods_type TEXT NOT NULL DEFAULT 'entity',
			points INTEGER NOT NULL DEFAULT 0,
			quantity INTEGER NOT NULL DEFAULT 1,
			status INTEGER NOT NULL DEFAULT 0,
			snapshot TEXT NOT NULL DEFAULT '',
			delivery TEXT,
			remarks TEXT NOT NULL DEFAULT ''
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	mem := ledger.NewMemoryStore()
	ledgerSvc := ledger.New(mem, nil, nil)
	store := NewGormStore(db, ledgerSvc)
	svc := mall.New(store, &ledgerBridge{svc: ledgerSvc})

	return &fixture{db: db, svc: svc, ledgerSvc: ledgerSvc, mem: mem}
}

func (f *fixture) seedUser(uid, points int64) {
	f.mem.SeedUser(uid, points, 0)
}

func (f *fixture) seedGoods(t *testing.T, g mall.Goods) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO mall_goods (id, name, type, points, stock, status, ext) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.Name, g.Type, g.Points, g.Stock, g.Status, mustJSON(g.Ext),
	).Error; err != nil {
		t.Fatalf("seed goods %d: %v", g.ID, err)
	}
}

func (f *fixture) goodsStock(t *testing.T, id int64) int64 {
	t.Helper()
	var stock int64
	if err := f.db.Table("mall_goods").Where("id = ?", id).Select("stock").Scan(&stock).Error; err != nil {
		t.Fatalf("read stock of goods %d: %v", id, err)
	}
	return stock
}

func (f *fixture) orderCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := f.db.Table("mall_order").Count(&n).Error; err != nil {
		t.Fatalf("count mall_order: %v", err)
	}
	return n
}

func (f *fixture) orders(t *testing.T) []orderRow {
	t.Helper()
	var rows []orderRow
	if err := f.db.Table("mall_order").Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("list mall_order: %v", err)
	}
	return rows
}

func vipGoods(id, points, stock int64) mall.Goods {
	return mall.Goods{ID: id, Name: "月卡", Type: mall.TypeVip, Points: points, Stock: stock, Status: mall.StatusOnShelf, Ext: map[string]any{"days": 30}}
}

// TestD09 is the 09-trade domain entry; G5 is the mall acceptance
// (商城库存防超卖 + 失败订单).
func TestD09(t *testing.T) {
	t.Run("G5", func(t *testing.T) {
		t.Run("redeem_vip_completes_and_deducts_real_ledger", testG5RedeemVipCompletesAndDeductsRealLedger)
		t.Run("entity_redeem_stays_pending", testG5EntityRedeemStaysPending)
		t.Run("balance_precheck_reads_real_ledger", testG5BalancePrecheckReadsRealLedger)
		t.Run("stock_insufficient_no_order_no_deduct", testG5StockInsufficientNoOrderNoDeduct)
		t.Run("last_unit_concurrent_exactly_one_winner", testG5LastUnitConcurrentExactlyOneWinner)
		t.Run("delivery_failure_rolls_back_and_records_failed_order", testG5DeliveryFailureRollsBackAndRecordsFailedOrder)
	})
}

// testG5RedeemVipCompletesAndDeductsRealLedger verifies the happy path across
// both module boundaries at once: the goods stock is really decremented in the
// DB, the order row carries the immutable snapshot and the completed status,
// and the real 18-domain ledger writes exactly one mall_redeem row with the
// exact v11 contract (biz_type/biz_id/delta/idempotency key/remark) and drops
// the user's balance by the total points.
func testG5RedeemVipCompletesAndDeductsRealLedger(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedGoods(t, vipGoods(10, 100, 5))
	f.seedUser(1, 1000)

	order, err := f.svc.Redeem(ctx, 1, 10, 2)
	if err != nil {
		t.Fatalf("Redeem err = %v, want nil", err)
	}
	if order.Status != mall.OrderCompleted || order.Points != 200 || order.Quantity != 2 {
		t.Fatalf("order = %+v, want status=1 points=200 quantity=2", order)
	}
	if order.Snapshot.GoodsID != 10 || order.Snapshot.Name != "月卡" || order.Snapshot.Points != 100 {
		t.Fatalf("order snapshot = %+v, want immutable goods snapshot", order.Snapshot)
	}
	// Ext survives the JSON round-trip (JSON numbers decode as float64).
	if _, ok := order.Snapshot.Ext["days"]; !ok {
		t.Fatalf("order snapshot ext = %+v, want days key preserved", order.Snapshot.Ext)
	}
	if order.Delivery == nil {
		t.Fatal("vip delivery = nil, want non-nil (auto-delivered → completed)")
	}

	// DB: stock really decremented 5 → 3, and the order row persisted with the
	// completed status and a non-empty snapshot/delivery.
	if got := f.goodsStock(t, 10); got != 3 {
		t.Fatalf("goods 10 stock = %d, want 3", got)
	}
	rows := f.orders(t)
	if len(rows) != 1 {
		t.Fatalf("mall_order rows = %d, want 1", len(rows))
	}
	if rows[0].Status != int8(mall.OrderCompleted) || rows[0].Points != 200 || rows[0].Quantity != 2 || rows[0].Snapshot == "" || rows[0].Delivery == "" {
		t.Fatalf("order row = %+v, want status=1 points=200 quantity=2 snapshot/delivery set", rows[0])
	}

	// Cross-module: the real ledger wrote one mall_redeem row with the exact
	// v11 key contract, and the user's balance dropped by 200.
	entries := f.mem.Rows()
	if len(entries) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(entries))
	}
	e := entries[0]
	if e.UserID != 1 || e.BizType != mall.BizMallRedeem || e.Delta != -200 || e.BalanceAfter != 800 {
		t.Fatalf("ledger entry = %+v, want uid=1 biz=mall_redeem delta=-200 balance_after=800", e)
	}
	if e.BizID != "mall_order:"+strconv.FormatInt(order.ID, 10) {
		t.Fatalf("ledger biz_id = %q, want %q", e.BizID, "mall_order:"+strconv.FormatInt(order.ID, 10))
	}
	if e.Remark != "积分商城兑换：月卡" {
		t.Fatalf("ledger remark = %q, want %q", e.Remark, "积分商城兑换：月卡")
	}
	wantKey := ledger.BuildIdempotencyKey(mall.BizMallRedeem, 1, strconv.FormatInt(order.ID, 10))
	if got, _ := f.ledgerSvc.IsReplay(ctx, mall.BizMallRedeem, 1, strconv.FormatInt(order.ID, 10)); !got {
		t.Fatalf("idempotency key %q not committed", wantKey)
	}
	if b, _ := f.ledgerSvc.Balance(ctx, 1); b != 800 {
		t.Fatalf("balance = %d, want 800", b)
	}
}

// testG5EntityRedeemStaysPending verifies the delivery boundary for entity
// goods: no auto-delivery, so the order stays status=0 (待发放) and delivery is
// null, while points and stock still settle.
func testG5EntityRedeemStaysPending(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedGoods(t, mall.Goods{ID: 20, Name: "实体周边", Type: mall.TypeEntity, Points: 50, Stock: 3, Status: mall.StatusOnShelf})
	f.seedUser(1, 500)

	order, err := f.svc.Redeem(ctx, 1, 20, 1)
	if err != nil {
		t.Fatalf("Redeem err = %v, want nil", err)
	}
	if order.Status != mall.OrderPending || order.Delivery != nil {
		t.Fatalf("entity order = %+v, want status=0 delivery=nil", order)
	}
	rows := f.orders(t)
	if len(rows) != 1 || rows[0].Status != int8(mall.OrderPending) || rows[0].Delivery != "" {
		t.Fatalf("entity order row = %+v, want status=0 empty delivery", rows)
	}
	if got := f.goodsStock(t, 20); got != 2 {
		t.Fatalf("goods 20 stock = %d, want 2", got)
	}
	if b, _ := f.ledgerSvc.Balance(ctx, 1); b != 450 {
		t.Fatalf("balance = %d, want 450 (500-50)", b)
	}
}

// testG5BalancePrecheckReadsRealLedger verifies the pre-transaction balance
// pre-check reads the real ledger: a balance below total points returns
// ErrPointsInsufficient (422) and leaves no order, no stock change and no
// ledger row.
func testG5BalancePrecheckReadsRealLedger(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedGoods(t, vipGoods(30, 100, 5))
	f.seedUser(1, 99) // 100 needed

	_, err := f.svc.Redeem(ctx, 1, 30, 1)
	if !errors.Is(err, mall.ErrPointsInsufficient) {
		t.Fatalf("Redeem err = %v, want ErrPointsInsufficient", err)
	}
	if code := mall.Code(err); code != "points_insufficient_balance" {
		t.Fatalf("Code = %q, want %q", code, "points_insufficient_balance")
	}
	if f.orderCount(t) != 0 {
		t.Fatal("balance precheck must leave no order")
	}
	if got := f.goodsStock(t, 30); got != 5 {
		t.Fatalf("goods 30 stock = %d, want unchanged 5", got)
	}
	if n := f.mem.RowCount(); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}
}

// testG5StockInsufficientNoOrderNoDeduct verifies the stock boundary at the DB
// level: a redeem beyond available stock returns ErrStockInsufficient (422),
// leaves stock unchanged, and writes neither an order nor a ledger row.
func testG5StockInsufficientNoOrderNoDeduct(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedGoods(t, vipGoods(40, 100, 2))
	f.seedUser(1, 1000)

	_, err := f.svc.Redeem(ctx, 1, 40, 3)
	if !errors.Is(err, mall.ErrStockInsufficient) {
		t.Fatalf("Redeem err = %v, want ErrStockInsufficient", err)
	}
	if code := mall.Code(err); code != "mall_stock_insufficient" {
		t.Fatalf("Code = %q, want %q", code, "mall_stock_insufficient")
	}
	if f.orderCount(t) != 0 {
		t.Fatal("stock insufficiency must leave no order (OrderWritten=false)")
	}
	if got := f.goodsStock(t, 40); got != 2 {
		t.Fatalf("goods 40 stock = %d, want unchanged 2", got)
	}
	if n := f.mem.RowCount(); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}
}

// testG5LastUnitConcurrentExactlyOneWinner drives G5's oversell-prevention
// acceptance: two users race for the last unit (stock=1); exactly one wins
// (stock=0, one status=1 order, one mall_redeem ledger row, that user's
// balance dropped), the other gets mall_stock_insufficient with no ledger
// effect. The goods type is vip (card issuance is not wired in this slice);
// the stock conditional update is type-agnostic.
func testG5LastUnitConcurrentExactlyOneWinner(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedGoods(t, vipGoods(50, 100, 1))
	f.seedUser(1, 1000)
	f.seedUser(2, 1000)

	type outcome struct {
		uid int64
		err error
	}
	out := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, uid := range []int64{1, 2} {
		wg.Add(1)
		go func(uid int64) {
			defer wg.Done()
			_, err := f.svc.Redeem(ctx, uid, 50, 1)
			out <- outcome{uid: uid, err: err}
		}(uid)
	}
	wg.Wait()
	close(out)

	wins, losers := 0, 0
	var winnerUID int64
	for o := range out {
		switch {
		case o.err == nil:
			wins++
			winnerUID = o.uid
		case errors.Is(o.err, mall.ErrStockInsufficient):
			losers++
		default:
			t.Fatalf("unexpected redeem outcome uid=%d err=%v", o.uid, o.err)
		}
	}
	if wins != 1 || losers != 1 {
		t.Fatalf("wins/losers = %d/%d, want 1/1", wins, losers)
	}

	if got := f.goodsStock(t, 50); got != 0 {
		t.Fatalf("goods 50 stock after race = %d, want 0", got)
	}
	rows := f.orders(t)
	if len(rows) != 1 || rows[0].Status != int8(mall.OrderCompleted) {
		t.Fatalf("order rows = %+v, want exactly one status=1 order", rows)
	}

	entries := f.mem.Rows()
	if len(entries) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(entries))
	}
	if entries[0].UserID != winnerUID || entries[0].Delta != -100 {
		t.Fatalf("ledger entry = %+v, want uid=%d delta=-100", entries[0], winnerUID)
	}
	loserUID := int64(1)
	if winnerUID == 1 {
		loserUID = 2
	}
	if b, _ := f.ledgerSvc.Balance(ctx, winnerUID); b != 900 {
		t.Fatalf("winner balance = %d, want 900", b)
	}
	if b, _ := f.ledgerSvc.Balance(ctx, loserUID); b != 1000 {
		t.Fatalf("loser balance = %d, want 1000", b)
	}
}

// testG5DeliveryFailureRollsBackAndRecordsFailedOrder verifies the exchange
// boundary: a card redeem (delivery = card assignment, not wired → empty card
// pool) fails after the order insert, so the whole exchange rolls back — stock
// restored, no completed order — and mall.Service records a status=2 failed
// order with the reason, while the original error is returned and points are
// never deducted (G5 积分不扣).
func testG5DeliveryFailureRollsBackAndRecordsFailedOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedGoods(t, mall.Goods{ID: 60, Name: "充值卡", Type: mall.TypeCard, Points: 50, Stock: 4, Status: mall.StatusOnShelf})
	f.seedUser(1, 1000)

	_, err := f.svc.Redeem(ctx, 1, 60, 1)
	if !errors.Is(err, mall.ErrCardStockEmpty) {
		t.Fatalf("Redeem err = %v, want ErrCardStockEmpty", err)
	}
	if code := mall.Code(err); code != "mall_card_stock_empty" {
		t.Fatalf("Code = %q, want %q", code, "mall_card_stock_empty")
	}

	// Rollback: stock restored, no completed order, points untouched.
	if got := f.goodsStock(t, 60); got != 4 {
		t.Fatalf("goods 60 stock = %d, want restored 4", got)
	}
	if b, _ := f.ledgerSvc.Balance(ctx, 1); b != 1000 {
		t.Fatalf("balance = %d, want 1000 (积分不扣)", b)
	}
	if n := f.mem.RowCount(); n != 0 {
		t.Fatalf("ledger rows = %d, want 0 (no deduction)", n)
	}

	// The failed order is the only row, with status=2 and the truncated reason.
	rows := f.orders(t)
	if len(rows) != 1 {
		t.Fatalf("mall_order rows = %d, want exactly the status=2 failed order", len(rows))
	}
	if rows[0].Status != int8(mall.OrderFailed) {
		t.Fatalf("failed order status = %d, want %d", rows[0].Status, mall.OrderFailed)
	}
	if rows[0].Remarks != "mall: card stock empty" {
		t.Fatalf("failed order remarks = %q, want %q", rows[0].Remarks, "mall: card stock empty")
	}
}
