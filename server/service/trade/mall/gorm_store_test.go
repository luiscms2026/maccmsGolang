package mall

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// mallSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 `user`, `points_log`, `mall_goods` and `mall_order`
// column shapes. The ledger's GormStore drives `user`/`points_log`; this
// adapter drives `mall_goods`/`mall_order`. The snapshot/delivery JSON columns
// are carried as TEXT so they round-trip without SQLite JSON coercion.
var mallSchemaDDL = []string{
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

// openMallTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN and busy_timeout makes
// concurrent transactions wait instead of failing, so the concurrent
// last-unit race genuinely overlaps the conditional stock update.
func openMallTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "mall.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range mallSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedMallUser(t *testing.T, db *gorm.DB, id, points, frozen int64) {
	t.Helper()
	if err := db.Exec("INSERT INTO user (id, points, points_froze) VALUES (?, ?, ?)", id, points, frozen).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

func seedMallGoods(t *testing.T, db *gorm.DB, id int64, name, typ string, points, stock int64, status int8, ext string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO mall_goods (id, name, type, points, stock, status, ext) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, name, typ, points, stock, status, ext,
	).Error; err != nil {
		t.Fatalf("seed goods %d: %v", id, err)
	}
}

func readMallStock(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var stock int64
	if err := db.Raw("SELECT stock FROM mall_goods WHERE id = ?", id).Row().Scan(&stock); err != nil {
		t.Fatalf("read stock for goods %d: %v", id, err)
	}
	return stock
}

func readMallUserPoints(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var pts int64
	if err := db.Raw("SELECT points FROM user WHERE id = ?", id).Row().Scan(&pts); err != nil {
		t.Fatalf("read points for user %d: %v", id, err)
	}
	return pts
}

// mallOrderRowView is the persisted mall_order row as the adapter wrote it
// (snapshot/delivery kept as text for round-trip assertions). NULL columns are
// read by their raw column names (not COALESCE), because an unaliased
// COALESCE expression loses the column name and GORM would not map it to the
// struct field.
type mallOrderRowView struct {
	ID        int64  `gorm:"column:id"`
	UserID    int64  `gorm:"column:user_id"`
	GoodsID   int64  `gorm:"column:goods_id"`
	GoodsName string `gorm:"column:goods_name"`
	GoodsType string `gorm:"column:goods_type"`
	Points    int64  `gorm:"column:points"`
	Quantity  int64  `gorm:"column:quantity"`
	Status    int8   `gorm:"column:status"`
	Snapshot  string `gorm:"column:snapshot"`
	Delivery  string `gorm:"column:delivery"`
	Remarks   string `gorm:"column:remarks"`
}

func readMallOrders(t *testing.T, db *gorm.DB) []mallOrderRowView {
	t.Helper()
	var rows []mallOrderRowView
	if err := db.Raw(
		"SELECT id, user_id, goods_id, goods_name, goods_type, points, quantity, status, snapshot, delivery, remarks FROM mall_order ORDER BY id",
	).Scan(&rows).Error; err != nil {
		t.Fatalf("read mall_order: %v", err)
	}
	return rows
}

func readMallPointsLog(t *testing.T, db *gorm.DB) []logRow {
	t.Helper()
	var rows []logRow
	if err := db.Raw(
		"SELECT id, user_id, points, biz_type, biz_id, idempotency_key, remarks, balance_after FROM points_log ORDER BY id",
	).Scan(&rows).Error; err != nil {
		t.Fatalf("read points_log: %v", err)
	}
	return rows
}

// logRow is one points_log row as the ledger GormStore writes it.
type logRow struct {
	ID             int64  `gorm:"column:id"`
	UserID         int64  `gorm:"column:user_id"`
	Points         int64  `gorm:"column:points"`
	BizType        string `gorm:"column:biz_type"`
	BizID          string `gorm:"column:biz_id"`
	IdempotencyKey string `gorm:"column:idempotency_key"`
	Remarks        string `gorm:"column:remarks"`
	BalanceAfter   int64  `gorm:"column:balance_after"`
}

// serviceLedger adapts the real 18-domain ledger.Service to mall.Ledger. The
// GormStore ignores the injected Ledger (it builds its own transaction-scoped
// ledger), so this bridge only satisfies mall.New's signature and would only be
// exercised by MemoryStore; it is never called in these tests.
type serviceLedger struct{ svc *ledger.Service }

func (b *serviceLedger) Record(ctx context.Context, userID int64, bizType, bizID string, delta int64, idemKey, remark string) error {
	_, err := b.svc.Record(ctx, userID, bizType, idemKey, delta, bizID, remark)
	return err
}

// newMallService wires the real GormStore over the real ledger.GormStore (the
// two share the same *gorm.DB), so every mall exchange is one DB transaction
// with its ledger effect.
func newMallService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	ledgerSvc := ledger.New(ledger.NewGormStore(db), nil, nil)
	return New(NewGormStore(db), &serviceLedger{svc: ledgerSvc})
}

// ——— 验收（TestD09/G05） ———

// TestD09 is the 09-trade domain entry; G05 is the points-mall exchange
// acceptance (库存防超卖 + 失败订单) exercised over the real GormStore +
// ledger.GormStore against a real SQL database (SQLite).
func TestD09(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("stock_one_concurrent_exactly_one_winner", testStockOneConcurrentExactlyOneWinner)
		t.Run("delivery_failure_records_status_2_points_unchanged", testDeliveryFailureRecordsStatus2PointsUnchanged)
		t.Run("ledger_failure_rolls_back_stock_and_order", testLedgerFailureRollsBackStockAndOrder)
		t.Run("vip_redeem_success_persists", testVipRedeemSuccessPersists)
		t.Run("entity_redeem_stays_pending", testEntityRedeemStaysPending)
	})
}

// testStockOneConcurrentExactlyOneWinner is the G5 oversell regression over
// the real conditional update: stock=1 with two users racing, exactly one
// wins (stock=0, one completed order, one negative mall_redeem ledger row, the
// winner's balance dropped), and the loser gets mall_stock_insufficient (422)
// with no order and no deduction.
func testStockOneConcurrentExactlyOneWinner(t *testing.T) {
	db := openMallTestDB(t)
	seedMallUser(t, db, 1, 1000, 0)
	seedMallUser(t, db, 2, 1000, 0)
	seedMallGoods(t, db, 50, "月卡", TypeVip, 100, 1, StatusOnShelf, `{"days":30}`)
	svc := newMallService(t, db)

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
			_, err := svc.Redeem(context.Background(), uid, 50, 1)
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
		case errors.Is(o.err, ErrStockInsufficient):
			losers++
			if code := Code(o.err); code != "mall_stock_insufficient" {
				t.Fatalf("loser code = %q, want mall_stock_insufficient", code)
			}
			if http := HTTPStatus(o.err); http != 422 {
				t.Fatalf("loser http = %d, want 422", http)
			}
		default:
			t.Fatalf("unexpected redeem outcome uid=%d err=%v", o.uid, o.err)
		}
	}
	if wins != 1 || losers != 1 {
		t.Fatalf("wins/losers = %d/%d, want 1/1", wins, losers)
	}

	if got := readMallStock(t, db, 50); got != 0 {
		t.Fatalf("stock in DB = %d, want 0", got)
	}

	orders := readMallOrders(t, db)
	if len(orders) != 1 || orders[0].Status != OrderCompleted {
		t.Fatalf("mall_order rows = %+v, want exactly one status=1 order", orders)
	}
	orderID := orders[0].ID

	logs := readMallPointsLog(t, db)
	if len(logs) != 1 {
		t.Fatalf("points_log rows = %d, want 1", len(logs))
	}
	l := logs[0]
	if l.UserID != winnerUID || l.BizType != BizMallRedeem || l.Points != -100 {
		t.Fatalf("ledger row = %+v, want uid=%d biz=mall_redeem points=-100", l, winnerUID)
	}
	if l.BizID != "mall_order:"+strconv.FormatInt(orderID, 10) {
		t.Fatalf("ledger biz_id = %q, want %q", l.BizID, "mall_order:"+strconv.FormatInt(orderID, 10))
	}
	wantKey := ledger.BuildIdempotencyKey(BizMallRedeem, winnerUID, strconv.FormatInt(orderID, 10))
	if l.IdempotencyKey != wantKey {
		t.Fatalf("idempotency_key = %q, want %q", l.IdempotencyKey, wantKey)
	}

	if got := readMallUserPoints(t, db, winnerUID); got != 900 {
		t.Fatalf("winner points = %d, want 900", got)
	}
	loserUID := int64(1)
	if winnerUID == 1 {
		loserUID = 2
	}
	if got := readMallUserPoints(t, db, loserUID); got != 1000 {
		t.Fatalf("loser points = %d, want 1000", got)
	}
}

// testDeliveryFailureRecordsStatus2PointsUnchanged is the G5 exchange-boundary
// regression over the real adapter: a card redeem (delivery = card assignment,
// not wired → empty card pool) fails after the order insert, so the
// transaction rolls back and the service records exactly one status=2 failed
// order; stock is restored and the user's points are untouched (积分不扣).
func testDeliveryFailureRecordsStatus2PointsUnchanged(t *testing.T) {
	db := openMallTestDB(t)
	seedMallUser(t, db, 1, 1000, 0)
	seedMallGoods(t, db, 60, "充值卡", TypeCard, 50, 4, StatusOnShelf, "")
	svc := newMallService(t, db)

	_, err := svc.Redeem(context.Background(), 1, 60, 1)
	if !errors.Is(err, ErrCardStockEmpty) {
		t.Fatalf("Redeem err = %v, want ErrCardStockEmpty", err)
	}
	if code := Code(err); code != "mall_card_stock_empty" {
		t.Fatalf("Code = %q, want mall_card_stock_empty", code)
	}

	if got := readMallStock(t, db, 60); got != 4 {
		t.Fatalf("stock = %d, want restored 4", got)
	}
	if got := readMallUserPoints(t, db, 1); got != 1000 {
		t.Fatalf("points = %d, want 1000 (积分不扣)", got)
	}
	if logs := readMallPointsLog(t, db); len(logs) != 0 {
		t.Fatalf("points_log rows = %d, want 0 (no deduction)", len(logs))
	}

	orders := readMallOrders(t, db)
	if len(orders) != 1 {
		t.Fatalf("mall_order rows = %d, want exactly the status=2 failed order", len(orders))
	}
	if orders[0].Status != OrderFailed {
		t.Fatalf("failed order status = %d, want %d", orders[0].Status, OrderFailed)
	}
	if orders[0].Remarks != "mall: card stock empty" {
		t.Fatalf("failed order remarks = %q, want %q", orders[0].Remarks, "mall: card stock empty")
	}
}

// testLedgerFailureRollsBackStockAndOrder drives GormStore.Exchange directly,
// bypassing the service's balance pre-check, to prove the deduction shares the
// exchange transaction: a ledger rejection rolls the stock decrement and the
// order insert back, so no half-spent state persists.
func testLedgerFailureRollsBackStockAndOrder(t *testing.T) {
	db := openMallTestDB(t)
	seedMallUser(t, db, 7, 0, 0) // points < goods.points → the deduction fails
	seedMallGoods(t, db, 70, "月卡", TypeVip, 100, 5, StatusOnShelf, `{"days":30}`)

	store := NewGormStore(db)
	goods, err := store.Goods(context.Background(), 70)
	if err != nil {
		t.Fatalf("Goods err = %v", err)
	}
	req := ExchangeRequest{UserID: 7, Goods: goods, Quantity: 1, Points: TotalPoints(goods.Points, 1)}

	_, err = store.Exchange(context.Background(), req, nil)
	if err == nil {
		t.Fatal("Exchange err = nil, want a ledger rejection")
	}
	var xerr *ExchangeError
	if !errors.As(err, &xerr) || !xerr.OrderWritten {
		t.Fatalf("Exchange err = %v, want *ExchangeError{OrderWritten:true}", err)
	}
	if !errors.Is(xerr.Err, ledger.ErrInsufficientBalance) {
		t.Fatalf("wrapped err = %v, want ledger.ErrInsufficientBalance", xerr.Err)
	}

	if got := readMallStock(t, db, 70); got != 5 {
		t.Fatalf("stock = %d, want restored 5", got)
	}
	if orders := readMallOrders(t, db); len(orders) != 0 {
		t.Fatalf("mall_order rows = %d, want 0 (insert rolled back)", len(orders))
	}
	if got := readMallUserPoints(t, db, 7); got != 0 {
		t.Fatalf("points = %d, want 0 (unchanged)", got)
	}
	if logs := readMallPointsLog(t, db); len(logs) != 0 {
		t.Fatalf("points_log rows = %d, want 0", len(logs))
	}
}

// testVipRedeemSuccessPersists asserts the happy path over the real adapter:
// a vip redeem decrements stock, writes one status=1 order with the delivery
// JSON and the immutable snapshot, and records exactly one negative mall_redeem
// ledger row keyed by the order id.
func testVipRedeemSuccessPersists(t *testing.T) {
	db := openMallTestDB(t)
	seedMallUser(t, db, 1, 1000, 0)
	seedMallGoods(t, db, 80, "月卡", TypeVip, 100, 5, StatusOnShelf, `{"days":30,"group_id":3}`)
	svc := newMallService(t, db)

	order, err := svc.Redeem(context.Background(), 1, 80, 2)
	if err != nil {
		t.Fatalf("Redeem err = %v", err)
	}
	if order.Status != OrderCompleted || order.Points != 200 || order.Quantity != 2 {
		t.Fatalf("order = %+v, want status=1 points=200 quantity=2", order)
	}
	if order.Delivery == nil || order.Delivery["type"] != "vip" {
		t.Fatalf("order.Delivery = %v, want {type:vip}", order.Delivery)
	}

	if got := readMallStock(t, db, 80); got != 3 {
		t.Fatalf("stock = %d, want 3", got)
	}
	if got := readMallUserPoints(t, db, 1); got != 800 {
		t.Fatalf("points = %d, want 800", got)
	}

	orders := readMallOrders(t, db)
	if len(orders) != 1 || orders[0].Status != OrderCompleted {
		t.Fatalf("mall_order = %+v, want exactly one status=1 order", orders)
	}
	// delivery JSON persisted on the row.
	if orders[0].Delivery == "" {
		t.Fatal("order delivery column empty, want JSON text")
	}

	logs := readMallPointsLog(t, db)
	if len(logs) != 1 {
		t.Fatalf("points_log rows = %d, want 1", len(logs))
	}
	if logs[0].Points != -200 || logs[0].BizType != BizMallRedeem || logs[0].BizID != "mall_order:"+strconv.FormatInt(orders[0].ID, 10) {
		t.Fatalf("ledger row = %+v, want points=-200 biz=mall_redeem biz_id=mall_order:%d", logs[0], orders[0].ID)
	}
}

// testEntityRedeemStaysPending asserts the entity branch: the exchange
// succeeds, deducts stock and points once, but leaves the order pending (0)
// with a NULL delivery, exactly like v11 MallOrderService::deliver returning
// null for entity.
func testEntityRedeemStaysPending(t *testing.T) {
	db := openMallTestDB(t)
	seedMallUser(t, db, 1, 500, 0)
	seedMallGoods(t, db, 90, "实物", TypeEntity, 40, 2, StatusOnShelf, "")
	svc := newMallService(t, db)

	order, err := svc.Redeem(context.Background(), 1, 90, 1)
	if err != nil {
		t.Fatalf("Redeem err = %v", err)
	}
	if order.Status != OrderPending || order.Delivery != nil {
		t.Fatalf("order = %+v, want pending with nil delivery", order)
	}

	if got := readMallStock(t, db, 90); got != 1 {
		t.Fatalf("stock = %d, want 1", got)
	}
	if got := readMallUserPoints(t, db, 1); got != 460 {
		t.Fatalf("points = %d, want 460", got)
	}

	orders := readMallOrders(t, db)
	if len(orders) != 1 || orders[0].Status != OrderPending || orders[0].Delivery != "" {
		t.Fatalf("mall_order = %+v, want one pending order with NULL delivery", orders)
	}

	logs := readMallPointsLog(t, db)
	if len(logs) != 1 || logs[0].Points != -40 {
		t.Fatalf("points_log = %+v, want one -40 row", logs)
	}
}
