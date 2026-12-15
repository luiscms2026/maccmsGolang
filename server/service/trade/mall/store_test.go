package mall

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
)

// syncLedger is a goroutine-safe Ledger double for the concurrency regression
// test. It records every deduction call so the test can assert the exact v11
// contract (biz_type / biz_id / delta / idempotency key / remark) of the one
// winner without racing. A non-nil err makes Record fail, modelling a ledger
// rejection.
type syncLedger struct {
	mu    sync.Mutex
	calls []ledgerCall
	err   error
}

func (l *syncLedger) Record(_ context.Context, userID int64, bizType, bizID string, delta int64, idemKey, remark string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, ledgerCall{userID, bizType, bizID, delta, idemKey, remark})
	return l.err
}

func (l *syncLedger) Calls() []ledgerCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ledgerCall(nil), l.calls...)
}

// TestMemoryStoreConcurrentLastUnitExactlyOneWinner is the G5 oversell
// regression: two users race for stock=1; the in-memory store's atomic Exchange
// must let exactly one win (stock 0, one completed order, one mall_redeem
// deduction and that user's balance dropped), while the loser gets
// ErrStockInsufficient with no order and no deduction.
func TestMemoryStoreConcurrentLastUnitExactlyOneWinner(t *testing.T) {
	store := NewMemoryStore()
	store.SeedGoods(Goods{ID: 50, Name: "月卡", Type: TypeVip, Points: 100, Stock: 1, Status: StatusOnShelf, Ext: map[string]any{"days": 30}})
	store.SeedUser(1, 1000)
	store.SeedUser(2, 1000)
	ledger := &syncLedger{}
	svc := New(store, ledger)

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
		default:
			t.Fatalf("unexpected redeem outcome uid=%d err=%v", o.uid, o.err)
		}
	}
	if wins != 1 || losers != 1 {
		t.Fatalf("wins/losers = %d/%d, want 1/1", wins, losers)
	}

	if got := store.Stock(50); got != 0 {
		t.Fatalf("stock after race = %d, want 0", got)
	}
	orders := store.Orders()
	if len(orders) != 1 || orders[0].Status != OrderCompleted {
		t.Fatalf("orders = %+v, want exactly one completed order", orders)
	}

	calls := ledger.Calls()
	if len(calls) != 1 {
		t.Fatalf("ledger calls = %d, want 1", len(calls))
	}
	if calls[0].userID != winnerUID || calls[0].bizType != BizMallRedeem || calls[0].delta != -100 {
		t.Fatalf("ledger call = %+v, want uid=%d biz=mall_redeem delta=-100", calls[0], winnerUID)
	}
	if calls[0].bizID != "mall_order:"+strconv.FormatInt(orders[0].ID, 10) {
		t.Fatalf("ledger biz_id = %q, want %q", calls[0].bizID, "mall_order:"+strconv.FormatInt(orders[0].ID, 10))
	}

	if got := store.Points(winnerUID); got != 900 {
		t.Fatalf("winner points = %d, want 900", got)
	}
	loserUID := int64(1)
	if winnerUID == 1 {
		loserUID = 2
	}
	if got := store.Points(loserUID); got != 1000 {
		t.Fatalf("loser points = %d, want 1000", got)
	}
}

// TestMemoryStoreDeliveryFailureRecordsFailedOrder is the G5 exchange-boundary
// regression: a card redeem (delivery = card assignment, not wired → empty card
// pool) fails before any points move; Service records exactly one status=2
// failed order with the reason, stock is restored, and the user's points are
// untouched (积分不扣).
func TestMemoryStoreDeliveryFailureRecordsFailedOrder(t *testing.T) {
	store := NewMemoryStore()
	store.SeedGoods(Goods{ID: 60, Name: "充值卡", Type: TypeCard, Points: 50, Stock: 4, Status: StatusOnShelf})
	store.SeedUser(1, 1000)
	ledger := &syncLedger{}
	svc := New(store, ledger)

	_, err := svc.Redeem(context.Background(), 1, 60, 1)
	if !errors.Is(err, ErrCardStockEmpty) {
		t.Fatalf("Redeem err = %v, want ErrCardStockEmpty", err)
	}
	if code := Code(err); code != "mall_card_stock_empty" {
		t.Fatalf("Code = %q, want %q", code, "mall_card_stock_empty")
	}

	if got := store.Stock(60); got != 4 {
		t.Fatalf("stock = %d, want restored 4", got)
	}
	if got := store.Points(1); got != 1000 {
		t.Fatalf("points = %d, want 1000 (积分不扣)", got)
	}
	if n := len(ledger.Calls()); n != 0 {
		t.Fatalf("ledger calls = %d, want 0 (no deduction)", n)
	}

	orders := store.Orders()
	if len(orders) != 1 {
		t.Fatalf("orders = %d, want exactly the status=2 failed order", len(orders))
	}
	if orders[0].Status != OrderFailed {
		t.Fatalf("failed order status = %d, want %d", orders[0].Status, OrderFailed)
	}
	if orders[0].Remarks != "mall: card stock empty" {
		t.Fatalf("failed order remarks = %q, want %q", orders[0].Remarks, "mall: card stock empty")
	}
}

// TestMemoryStoreLedgerFailureRollsBackStockAndOrder verifies the in-memory
// analogue of the adapter's single transaction for the points-deduction
// failure branch: when the ledger rejects the deduction, the stock decrement
// and the tentative order are rolled back, the error carries OrderWritten=true
// (so Service records a failed order), and no net points/stock move.
func TestMemoryStoreLedgerFailureRollsBackStockAndOrder(t *testing.T) {
	store := NewMemoryStore()
	store.SeedGoods(Goods{ID: 70, Name: "月卡", Type: TypeVip, Points: 100, Stock: 5, Status: StatusOnShelf})
	store.SeedUser(1, 1000)
	cause := errors.New("ledger: insufficient")
	ledger := &syncLedger{err: cause}
	svc := New(store, ledger)

	_, err := svc.Redeem(context.Background(), 1, 70, 1)
	if !errors.Is(err, cause) {
		t.Fatalf("Redeem err = %v, want the ledger cause", err)
	}

	// Rollback: stock restored, no completed order, points untouched.
	if got := store.Stock(70); got != 5 {
		t.Fatalf("stock = %d, want restored 5", got)
	}
	if got := store.Points(1); got != 1000 {
		t.Fatalf("points = %d, want 1000", got)
	}

	// The failed order is the only row, with status=2.
	orders := store.Orders()
	if len(orders) != 1 || orders[0].Status != OrderFailed {
		t.Fatalf("orders = %+v, want exactly one status=2 failed order", orders)
	}
}

// TestMemoryStoreUnknownTypeStaysPending mirrors v11 MallOrderService::deliver:
// a goods type other than vip/card/download_quota is not auto-delivered, so the
// exchange succeeds, deducts stock and points once, and leaves the order
// pending with nil delivery rather than failing with mall_goods_unavailable.
func TestMemoryStoreUnknownTypeStaysPending(t *testing.T) {
	store := NewMemoryStore()
	store.SeedGoods(Goods{ID: 80, Name: "自定义", Type: "custom", Points: 40, Stock: 2, Status: StatusOnShelf})
	store.SeedUser(1, 500)
	ledger := &syncLedger{}
	svc := New(store, ledger)

	order, err := svc.Redeem(context.Background(), 1, 80, 1)
	if err != nil {
		t.Fatalf("Redeem err = %v, want nil", err)
	}
	if order.Status != OrderPending || order.Delivery != nil {
		t.Fatalf("order = %+v, want pending with nil delivery", order)
	}

	if got := store.Stock(80); got != 1 {
		t.Fatalf("stock = %d, want 1", got)
	}
	if got := store.Points(1); got != 460 {
		t.Fatalf("points = %d, want 460", got)
	}
	calls := ledger.Calls()
	if len(calls) != 1 || calls[0].delta != -40 {
		t.Fatalf("ledger calls = %+v, want exactly one -40 deduction", calls)
	}
	orders := store.Orders()
	if len(orders) != 1 || orders[0].Status != OrderPending {
		t.Fatalf("orders = %+v, want exactly one pending order", orders)
	}
}
