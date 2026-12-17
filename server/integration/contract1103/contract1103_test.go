// Package contract1103 is the Q1103 cross-package contract regression for the
// D09 商城 + D18 积分台账 boundary: 商城库存与积分流水事务回滚联测 (mall stock
// boundary + points-ledger transaction rollback, composed across the package
// boundary). It drives the REAL mall redeem slice (service/trade/mall.Service +
// mall.GormStore, delivered by T45) against the REAL points-ledger slice
// (service/points/ledger.GormStore + Service.List/Balance, delivered by T55)
// over ONE shared isolated SQLite database, exactly as an integrator would
// mount POST /api/mall/orders beside GET /api/user/points(/ledger).
//
// Scope audit (why these tests and not others):
//
//   - The mall redeem write path was previously proven only in isolation. The
//     mall package's own GormStore tests (TestD09/G05 in
//     service/trade/mall/gorm_store_test.go) assert the conditional stock
//     decrement, the concurrent last-unit race, the delivery-failure rollback
//     and the ledger-failure rollback by reading mall_goods / mall_order /
//     points_log directly. They never composed the write with the T55 read
//     surface: nobody proved that a mall_redeem ledger row produced by the
//     real exchange is visible (and correctly shaped) through
//     ledger.Service.List, or that a rolled-back exchange leaves NO row visible
//     through that same read API. This package is that first closed loop.
//   - The ledger.List semantics (biz_type filter, date window, pagination,
//     id-DESC order, cross-user isolation, read-only guarantee) are owned by
//     service/points/ledger/list_test.go against a MemoryStore and are NOT
//     re-modelled here. Only the mall→ledger composition is new.
//   - NOT re-modelled here (already owned): the oversell concurrency race
//     (service/trade/mall/gorm_store_test.go), the goods dictionary CRUD and
//     order complete (service/trade/malladmin + api/v1/cmsadmin/mall), and the
//     payment-order / card / cash slices.
//
// 未接线项 (recorded, not silently claimed):
//
//  1. The frontend redeem HTTP route (POST /api/mall/orders, V38082) has no
//     handler: server/api/v1/trade/ contains only cards/orders/payconfig/
//     upgrade; there is no api/v1/trade/mall, and initBizRouter is still the
//     integrator's placeholder. Only the admin surface
//     (api/v1/cmsadmin/mall) exists.
//  2. The D18 A1 read endpoints (GET /api/user/points = V34501,
//     GET /api/user/points/ledger = V34538) have no HTTP/UserAuth adapter:
//     T55 delivered service-level List/Balance only; the controller, the
//     UserAuth middleware mount and the balance+total_pages response assembly
//     are the integrator's serial work.
//  3. mall.GormStore deliberately ignores the injected mall.Ledger and builds
//     its own transaction-scoped ledger from the same *gorm.DB (see
//     txLedger). The ledgerBridge below is passed to mall.New only so the
//     composition is honest for the MemoryStore path; on the GormStore path
//     the two slices share the database rather than a Service instance.
//
// V/G 对照 (recorded): V38082 (POST /api/mall/orders, 积分商城兑换下单) is the
// write surface this contract composes at the service level; V34501
// (GET /api/user/points) and V34538 (GET /api/user/points/ledger) are the D18
// read surfaces that ledger.Service.Balance/List exercise here. Business
// scenario TestD09/G05 (商城库存防超卖 + 失败订单): the contract re-asserts the
// G05 failure-order/rollback guarantee through the cross-package read path
// rather than re-modelling the already-covered concurrency race.
//
// Everything runs with synthetic data only (isolated SQLite in t.TempDir()):
// no network, no MySQL/Valkey, no real credentials, so the whole suite runs
// under `--network none`.
package contract1103

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// contractSchemaDDL is the synthetic SQLite shape of the four tables the two
// slices share, structurally identical to the v11 migration columns and to
// service/trade/mall's own gorm_store_test schema:
//
//   - `user` (id, points, points_froze) — driven by ledger.GormStore;
//   - `points_log` (signed points delta + balance_after + idempotency_key UK)
//     — written by ledger.GormStore, read by its ListEntries;
//   - `mall_goods` / `mall_order` (stock / snapshot / delivery / status) —
//     driven by mall.GormStore.
//
// snapshot/delivery are TEXT so they round-trip without SQLite JSON coercion.
var contractSchemaDDL = []string{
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
	`CREATE UNIQUE INDEX uk_idempotency_key ON points_log (idempotency_key)`,
	`CREATE TABLE mall_goods (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		type TEXT NOT NULL DEFAULT '',
		points INTEGER NOT NULL DEFAULT 0,
		stock INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 0,
		sort INTEGER NOT NULL DEFAULT 0,
		ext TEXT NULL,
		created_at datetime NULL,
		updated_at datetime NULL
	)`,
	`CREATE TABLE mall_order (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		goods_id INTEGER NOT NULL DEFAULT 0,
		goods_name TEXT NOT NULL DEFAULT '',
		goods_type TEXT NOT NULL DEFAULT '',
		points INTEGER NOT NULL DEFAULT 0,
		quantity INTEGER NOT NULL DEFAULT 1,
		status INTEGER NOT NULL DEFAULT 0,
		snapshot TEXT NULL,
		delivery TEXT NULL,
		remarks TEXT NOT NULL DEFAULT '',
		completed_at datetime NULL,
		created_at datetime NULL
	)`,
	`CREATE INDEX idx_user_time ON mall_order (user_id, created_at)`,
	`CREATE INDEX idx_goods ON mall_order (goods_id)`,
	`CREATE INDEX idx_status_time ON mall_order (status, created_at)`,
}

// ledgerBridge adapts the REAL 18-domain ledger.Service to the mall.Ledger
// interface (mall.Ledger.Record has bizID before idemKey; ledger.Service.Record
// has idemKey before bizID — the adapter maps them correctly). The real
// mall.GormStore ignores the injected Ledger and builds its own
// transaction-scoped ledger (未接线项 3), but this bridge keeps the mall.New
// composition honest and is the exact shape production wiring would supply.
type ledgerBridge struct{ svc *ledger.Service }

func (b ledgerBridge) Record(ctx context.Context, userID int64, bizType, bizID string, delta int64, idemKey, remark string) error {
	_, err := b.svc.Record(ctx, userID, bizType, idemKey, delta, bizID, remark)
	return err
}

// orderRow is the mall_order shape the rollback assertions read back.
type orderRow struct {
	ID      int64  `gorm:"column:id"`
	Status  int8   `gorm:"column:status"`
	Remarks string `gorm:"column:remarks"`
}

// openContractDB opens a temp-file SQLite database with the shared schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, mirroring the mall package's
// own fixture so the conditional stock update semantics are genuinely
// transactional.
func openContractDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "contract1103.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range contractSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedContractUser(t *testing.T, db *gorm.DB, id, points, frozen int64) {
	t.Helper()
	if err := db.Exec("INSERT INTO user (id, points, points_froze) VALUES (?, ?, ?)", id, points, frozen).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func seedContractGoods(t *testing.T, db *gorm.DB, id int64, name, typ string, points, stock int64, status int8, ext string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO mall_goods (id, name, type, points, stock, status, ext) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, name, typ, points, stock, status, ext,
	).Error; err != nil {
		t.Fatalf("seed goods %d: %v", id, err)
	}
}

func readContractStock(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var stock int64
	if err := db.Raw("SELECT stock FROM mall_goods WHERE id = ?", id).Row().Scan(&stock); err != nil {
		t.Fatalf("read stock for goods %d: %v", id, err)
	}
	return stock
}

func readContractOrders(t *testing.T, db *gorm.DB) []orderRow {
	t.Helper()
	var rows []orderRow
	if err := db.Raw("SELECT id, status, remarks FROM mall_order ORDER BY id").Scan(&rows).Error; err != nil {
		t.Fatalf("read mall_order: %v", err)
	}
	return rows
}

// newContractServices wires the REAL mall.Service and the REAL ledger.Service
// over one shared *gorm.DB: the mall GormStore writes the mall_redeem row (via
// its transaction-scoped ledger) and the ledger Service reads it back through
// List/Balance, the two T45/T55 surfaces this contract composes.
func newContractServices(t *testing.T, db *gorm.DB) (*mall.Service, *ledger.Service) {
	t.Helper()
	ledgerSvc := ledger.New(ledger.NewGormStore(db), nil, nil)
	mallSvc := mall.New(mall.NewGormStore(db), ledgerBridge{svc: ledgerSvc})
	return mallSvc, ledgerSvc
}

// listRedeem is the T55 read assertion helper: List(uid, mall_redeem) over the
// widest window.
func listRedeem(t *testing.T, svc *ledger.Service, uid int64) *ledger.ListResult {
	t.Helper()
	res, err := svc.List(context.Background(), uid, ledger.BizMallRedeem, "", "", 1, 20)
	if err != nil {
		t.Fatalf("List(mall_redeem): %v", err)
	}
	return res
}

// TestD09 is the D09 domain entry for this contract (the same convention as the
// mall package's TestD09/G05 and the other contract100x packages), so
// `go test ./... -run '^TestD09$'` runs the mall↔ledger rollback loop.
func TestD09(t *testing.T) {
	t.Run("contract1103", func(t *testing.T) {
		t.Run("redeem_success_readable_via_ledger_list", testRedeemSuccessReadableViaLedgerList)
		t.Run("delivery_failure_rollback_invisible_via_ledger_list", testDeliveryFailureRollbackInvisibleViaLedgerList)
		t.Run("stock_insufficient_no_ledger_no_order", testStockInsufficientNoLedgerNoOrder)
		t.Run("balance_precheck_rejection_no_side_effect", testBalancePrecheckRejectionNoSideEffect)
		t.Run("ledger_rejection_mid_transaction_rolls_back", testLedgerRejectionMidTransactionRollsBack)
	})
}

// testRedeemSuccessReadableViaLedgerList is the positive cross-package loop: a
// vip redeem through the real mall.Service (T45) writes exactly one mall_redeem
// ledger row, and the real ledger.Service.List (T55) reads it back with the
// correct signed delta, balance_after, biz_id and remark; the biz_type filter
// and Balance complete the same closed loop.
func testRedeemSuccessReadableViaLedgerList(t *testing.T) {
	db := openContractDB(t)
	seedContractUser(t, db, 1, 1000, 0)
	seedContractGoods(t, db, 80, "月卡", mall.TypeVip, 100, 5, mall.StatusOnShelf, `{"days":30}`)
	mallSvc, ledgerSvc := newContractServices(t, db)

	order, err := mallSvc.Redeem(context.Background(), 1, 80, 2)
	if err != nil {
		t.Fatalf("Redeem err = %v", err)
	}
	if order.Status != mall.OrderCompleted || order.Points != 200 || order.Quantity != 2 {
		t.Fatalf("order = %+v, want status=1 points=200 quantity=2", order)
	}

	// T55 read path sees the T45 write.
	res := listRedeem(t, ledgerSvc, 1)
	if res.Total != 1 || len(res.Items) != 1 {
		t.Fatalf("List(mall_redeem) total/items = %d/%d, want 1/1", res.Total, len(res.Items))
	}
	e := res.Items[0]
	if e.Delta != -200 {
		t.Fatalf("ledger delta = %d, want -200", e.Delta)
	}
	if e.BalanceAfter != 800 {
		t.Fatalf("ledger balance_after = %d, want 800", e.BalanceAfter)
	}
	if e.BizType != ledger.BizMallRedeem {
		t.Fatalf("ledger biz_type = %q, want %q", e.BizType, ledger.BizMallRedeem)
	}
	if e.BizID != "mall_order:"+strconv.FormatInt(order.ID, 10) {
		t.Fatalf("ledger biz_id = %q, want %q", e.BizID, "mall_order:"+strconv.FormatInt(order.ID, 10))
	}
	if e.Remark != "积分商城兑换：月卡" {
		t.Fatalf("ledger remark = %q, want %q", e.Remark, "积分商城兑换：月卡")
	}
	if e.IdempotentReplay {
		t.Fatal("fresh redeem must not be reported as an idempotent replay")
	}

	// The biz_type filter is exercised against a real mall-produced row.
	if got := listRedeem(t, ledgerSvc, 1); got.Total != 1 {
		t.Fatalf("re-list total = %d, want 1", got.Total)
	}
	other, err := ledgerSvc.List(context.Background(), 1, ledger.BizSignIn, "", "", 1, 20)
	if err != nil {
		t.Fatalf("List(sign_in): %v", err)
	}
	if other.Total != 0 {
		t.Fatalf("List(sign_in) total = %d, want 0 (filter must not leak mall_redeem)", other.Total)
	}

	// Balance reflects the same deduction as the ledger row.
	bal, err := ledgerSvc.Balance(context.Background(), 1)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if bal != 800 {
		t.Fatalf("Balance = %d, want 800", bal)
	}
	if got := readContractStock(t, db, 80); got != 3 {
		t.Fatalf("stock = %d, want 3", got)
	}
}

// testDeliveryFailureRollbackInvisibleViaLedgerList is the transaction-rollback
// negative read through the T55 surface: a card redeem fails in delivery after
// the order insert and points deduction, the exchange transaction rolls back,
// and the rollback is visible through the SAME List/Balance read API as the
// success path — no orphan mall_redeem row, no balance change, restored stock,
// and exactly one status=2 failed order.
func testDeliveryFailureRollbackInvisibleViaLedgerList(t *testing.T) {
	db := openContractDB(t)
	seedContractUser(t, db, 1, 1000, 0)
	seedContractGoods(t, db, 60, "充值卡", mall.TypeCard, 50, 4, mall.StatusOnShelf, "")
	mallSvc, ledgerSvc := newContractServices(t, db)

	_, err := mallSvc.Redeem(context.Background(), 1, 60, 1)
	if !errors.Is(err, mall.ErrCardStockEmpty) {
		t.Fatalf("Redeem err = %v, want ErrCardStockEmpty", err)
	}
	if code := mall.Code(err); code != "mall_card_stock_empty" {
		t.Fatalf("Code = %q, want mall_card_stock_empty", code)
	}
	if http := mall.HTTPStatus(err); http != 422 {
		t.Fatalf("HTTPStatus = %d, want 422", http)
	}

	// The rolled-back deduction must be invisible through the T55 read API.
	if res := listRedeem(t, ledgerSvc, 1); res.Total != 0 {
		t.Fatalf("List(mall_redeem) total = %d, want 0 (deduction rolled back)", res.Total)
	}
	bal, err := ledgerSvc.Balance(context.Background(), 1)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if bal != 1000 {
		t.Fatalf("Balance = %d, want 1000 (积分不扣)", bal)
	}
	if got := readContractStock(t, db, 60); got != 4 {
		t.Fatalf("stock = %d, want restored 4", got)
	}

	orders := readContractOrders(t, db)
	if len(orders) != 1 || orders[0].Status != mall.OrderFailed {
		t.Fatalf("mall_order = %+v, want exactly one status=2 failed order", orders)
	}
	if orders[0].Remarks != "mall: card stock empty" {
		t.Fatalf("failed order remarks = %q, want %q", orders[0].Remarks, "mall: card stock empty")
	}
}

// testStockInsufficientNoLedgerNoOrder is the pre-insert stock negative read
// through the T55 surface: a 0-row conditional stock decrement returns
// mall_stock_insufficient before any order insert or deduction, so no ledger
// row appears and no order is written.
func testStockInsufficientNoLedgerNoOrder(t *testing.T) {
	db := openContractDB(t)
	seedContractUser(t, db, 1, 1000, 0)
	seedContractGoods(t, db, 50, "月卡", mall.TypeVip, 100, 0, mall.StatusOnShelf, `{"days":30}`)
	mallSvc, ledgerSvc := newContractServices(t, db)

	_, err := mallSvc.Redeem(context.Background(), 1, 50, 1)
	if !errors.Is(err, mall.ErrStockInsufficient) {
		t.Fatalf("Redeem err = %v, want ErrStockInsufficient", err)
	}
	if code := mall.Code(err); code != "mall_stock_insufficient" {
		t.Fatalf("Code = %q, want mall_stock_insufficient", code)
	}
	if http := mall.HTTPStatus(err); http != 422 {
		t.Fatalf("HTTPStatus = %d, want 422", http)
	}

	if res := listRedeem(t, ledgerSvc, 1); res.Total != 0 {
		t.Fatalf("List(mall_redeem) total = %d, want 0", res.Total)
	}
	if orders := readContractOrders(t, db); len(orders) != 0 {
		t.Fatalf("mall_order rows = %d, want 0", len(orders))
	}
	bal, err := ledgerSvc.Balance(context.Background(), 1)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if bal != 1000 {
		t.Fatalf("Balance = %d, want 1000 (unchanged)", bal)
	}
}

// testBalancePrecheckRejectionNoSideEffect is the pre-transaction balance
// negative: the service pre-check reads user.points before any transaction
// opens, so an insufficient balance rejects with points_insufficient_balance
// and leaves stock, orders and the ledger untouched.
func testBalancePrecheckRejectionNoSideEffect(t *testing.T) {
	db := openContractDB(t)
	seedContractUser(t, db, 1, 50, 0)
	seedContractGoods(t, db, 50, "月卡", mall.TypeVip, 100, 5, mall.StatusOnShelf, `{"days":30}`)
	mallSvc, ledgerSvc := newContractServices(t, db)

	_, err := mallSvc.Redeem(context.Background(), 1, 50, 1)
	if !errors.Is(err, mall.ErrPointsInsufficient) {
		t.Fatalf("Redeem err = %v, want ErrPointsInsufficient", err)
	}
	if code := mall.Code(err); code != "points_insufficient_balance" {
		t.Fatalf("Code = %q, want points_insufficient_balance", code)
	}
	if http := mall.HTTPStatus(err); http != 422 {
		t.Fatalf("HTTPStatus = %d, want 422", http)
	}

	if res := listRedeem(t, ledgerSvc, 1); res.Total != 0 {
		t.Fatalf("List(mall_redeem) total = %d, want 0", res.Total)
	}
	if orders := readContractOrders(t, db); len(orders) != 0 {
		t.Fatalf("mall_order rows = %d, want 0", len(orders))
	}
	if got := readContractStock(t, db, 50); got != 5 {
		t.Fatalf("stock = %d, want 5 (unchanged)", got)
	}
	bal, err := ledgerSvc.Balance(context.Background(), 1)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if bal != 50 {
		t.Fatalf("Balance = %d, want 50 (unchanged)", bal)
	}
}

// testLedgerRejectionMidTransactionRollsBack is the points-ledger rollback
// core: it drives mall.GormStore.Exchange directly (bypassing the service's
// balance pre-check) so the in-transaction conditional deduction is the thing
// that fails. The ledger rejection rolls the stock decrement and the order
// insert back, and the rollback is read through the T55 surface — no
// mall_redeem row, unchanged balance, restored stock, no order.
func testLedgerRejectionMidTransactionRollsBack(t *testing.T) {
	db := openContractDB(t)
	seedContractUser(t, db, 7, 0, 0) // points < goods.points → the deduction fails
	seedContractGoods(t, db, 70, "月卡", mall.TypeVip, 100, 5, mall.StatusOnShelf, `{"days":30}`)
	_, ledgerSvc := newContractServices(t, db)

	store := mall.NewGormStore(db)
	goods, err := store.Goods(context.Background(), 70)
	if err != nil {
		t.Fatalf("Goods: %v", err)
	}
	req := mall.ExchangeRequest{UserID: 7, Goods: goods, Quantity: 1, Points: mall.TotalPoints(goods.Points, 1)}

	_, err = store.Exchange(context.Background(), req, nil)
	if err == nil {
		t.Fatal("Exchange err = nil, want a ledger rejection")
	}
	var xerr *mall.ExchangeError
	if !errors.As(err, &xerr) || !xerr.OrderWritten {
		t.Fatalf("Exchange err = %v, want *ExchangeError{OrderWritten:true}", err)
	}
	if !errors.Is(xerr.Err, ledger.ErrInsufficientBalance) {
		t.Fatalf("wrapped err = %v, want ledger.ErrInsufficientBalance", xerr.Err)
	}

	if res := listRedeem(t, ledgerSvc, 7); res.Total != 0 {
		t.Fatalf("List(mall_redeem) total = %d, want 0 (deduction rolled back)", res.Total)
	}
	if orders := readContractOrders(t, db); len(orders) != 0 {
		t.Fatalf("mall_order rows = %d, want 0 (insert rolled back)", len(orders))
	}
	if got := readContractStock(t, db, 70); got != 5 {
		t.Fatalf("stock = %d, want restored 5", got)
	}
	bal, err := ledgerSvc.Balance(context.Background(), 7)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if bal != 0 {
		t.Fatalf("Balance = %d, want 0 (unchanged)", bal)
	}
}
