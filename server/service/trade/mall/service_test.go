package mall

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type ledgerCall struct {
	userID  int64
	bizType string
	bizID   string
	delta   int64
	idemKey string
	remark  string
}

type fakeLedger struct {
	calls []ledgerCall
	err   error
}

func (l *fakeLedger) Record(_ context.Context, userID int64, bizType, bizID string, delta int64, idemKey, remark string) error {
	l.calls = append(l.calls, ledgerCall{userID, bizType, bizID, delta, idemKey, remark})
	return l.err
}

type failureRecord struct {
	req    ExchangeRequest
	reason string
}

type fakeStore struct {
	goods        map[int64]Goods
	points       map[int64]int64
	exchangeFn   func(ctx context.Context, req ExchangeRequest, ledger Ledger) (Order, error)
	exchangeCall int
	failures     []failureRecord
}

func (s *fakeStore) Goods(_ context.Context, id int64) (Goods, error) {
	g, ok := s.goods[id]
	if !ok {
		return Goods{}, ErrGoodsUnavailable
	}
	return g, nil
}

func (s *fakeStore) UserPoints(_ context.Context, userID int64) (int64, error) {
	return s.points[userID], nil
}

func (s *fakeStore) Exchange(ctx context.Context, req ExchangeRequest, ledger Ledger) (Order, error) {
	s.exchangeCall++
	if s.exchangeFn != nil {
		return s.exchangeFn(ctx, req, ledger)
	}
	return Order{}, nil
}

func (s *fakeStore) RecordFailure(_ context.Context, req ExchangeRequest, reason string) error {
	s.failures = append(s.failures, failureRecord{req: req, reason: reason})
	return nil
}

func newTestGoods() Goods {
	return Goods{ID: 10, Name: "月卡", Type: TypeVip, Points: 100, Stock: 5, Status: StatusOnShelf, Ext: map[string]any{"days": 30}}
}

func TestRedeemValidationShortCircuits(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{
		goods:  map[int64]Goods{10: newTestGoods()},
		points: map[int64]int64{1: 1000},
	}
	svc := New(store, &fakeLedger{})

	cases := []struct {
		name     string
		goodsID  int64
		quantity int
		wantErr  error
	}{
		{"quantity zero", 10, 0, ErrInvalidQuantity},
		{"goods missing", 999, 1, ErrGoodsUnavailable},
		{"card quantity not one", 20, 2, ErrInvalidQuantity},
		{"zero points goods", 30, 1, ErrInvalidPoints},
	}
	// extra goods rows for the card/points cases.
	store.goods[20] = Goods{ID: 20, Name: "卡", Type: TypeCard, Points: 50, Stock: 5, Status: StatusOnShelf}
	store.goods[30] = Goods{ID: 30, Name: "免费", Type: TypeEntity, Points: 0, Stock: 5, Status: StatusOnShelf}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Redeem(ctx, 1, tc.goodsID, tc.quantity)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Redeem() error = %v, want %v", err, tc.wantErr)
			}
		})
	}

	if store.exchangeCall != 0 {
		t.Fatalf("Exchange called %d times for validation failures, want 0", store.exchangeCall)
	}
}

func TestRedeemBalancePrecheckLeavesNoOrder(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{
		goods:  map[int64]Goods{10: newTestGoods()},
		points: map[int64]int64{1: 99}, // 100 points needed, only 99
	}
	svc := New(store, &fakeLedger{})

	_, err := svc.Redeem(ctx, 1, 10, 1)
	if !errors.Is(err, ErrPointsInsufficient) {
		t.Fatalf("Redeem() error = %v, want ErrPointsInsufficient", err)
	}
	if store.exchangeCall != 0 {
		t.Fatalf("Exchange called %d times on balance precheck, want 0", store.exchangeCall)
	}
	if len(store.failures) != 0 {
		t.Fatalf("RecordFailure called %d times, want 0 (precheck leaves no order)", len(store.failures))
	}
}

func TestRedeemSuccessDeductsThroughLedger(t *testing.T) {
	ctx := context.Background()
	ledger := &fakeLedger{}
	store := &fakeStore{
		goods:  map[int64]Goods{10: newTestGoods()},
		points: map[int64]int64{1: 1000},
	}
	// Simulate the adapter's atomic exchange: decrement stock, insert the
	// order (id 1), deduct via LedgerArgs, deliver vip.
	store.exchangeFn = func(_ context.Context, req ExchangeRequest, l Ledger) (Order, error) {
		_, ok := DecrementStock(req.Goods.Stock, int64(req.Quantity))
		if !ok {
			return Order{}, &ExchangeError{Err: ErrStockInsufficient}
		}
		bizType, bizID, delta, idemKey, remark := LedgerArgs(1, req.Points, req.Goods.Name)
		if err := l.Record(ctx, req.UserID, bizType, bizID, delta, idemKey, remark); err != nil {
			return Order{}, &ExchangeError{Err: err, OrderWritten: true}
		}
		return Order{
			ID: 1, UserID: req.UserID, GoodsID: req.Goods.ID, GoodsName: req.Goods.Name,
			GoodsType: req.Goods.Type, Points: req.Points, Quantity: req.Quantity,
			Status: OrderCompleted, Snapshot: BuildSnapshot(req.Goods),
			Delivery: map[string]any{"type": "vip", "days": 30},
		}, nil
	}

	svc := New(store, ledger)
	order, err := svc.Redeem(ctx, 1, 10, 2)
	if err != nil {
		t.Fatalf("Redeem() error = %v", err)
	}
	if order.Status != OrderCompleted || order.Points != 200 || order.Quantity != 2 {
		t.Fatalf("Redeem() order = %+v, want status=1 points=200 quantity=2", order)
	}
	if len(ledger.calls) != 1 {
		t.Fatalf("ledger.Record calls = %d, want 1", len(ledger.calls))
	}
	c := ledger.calls[0]
	if c.userID != 1 || c.bizType != BizMallRedeem || c.bizID != "mall_order:1" || c.delta != -200 || c.idemKey != "1" || c.remark != "积分商城兑换：月卡" {
		t.Fatalf("ledger call mismatch: %+v", c)
	}
	if len(store.failures) != 0 {
		t.Fatalf("RecordFailure called on success, want 0")
	}
}

func TestRedeemStockInsufficientLeavesNoFailedOrder(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{
		goods:  map[int64]Goods{10: newTestGoods()},
		points: map[int64]int64{1: 1000},
	}
	store.exchangeFn = func(_ context.Context, _ ExchangeRequest, _ Ledger) (Order, error) {
		// stock conditional update fails before the order insert.
		return Order{}, &ExchangeError{Err: ErrStockInsufficient}
	}
	svc := New(store, &fakeLedger{})

	_, err := svc.Redeem(ctx, 1, 10, 1)
	if !errors.Is(err, ErrStockInsufficient) {
		t.Fatalf("Redeem() error = %v, want ErrStockInsufficient", err)
	}
	if len(store.failures) != 0 {
		t.Fatalf("RecordFailure called %d times on stock insufficiency, want 0", len(store.failures))
	}
}

func TestRedeemPostInsertFailureRecordsFailedOrder(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{
		goods:  map[int64]Goods{10: newTestGoods()},
		points: map[int64]int64{1: 1000},
	}
	cause := errors.New("delivery failed: card stock empty")
	store.exchangeFn = func(_ context.Context, _ ExchangeRequest, _ Ledger) (Order, error) {
		// order row was inserted, then delivery failed inside the transaction.
		return Order{}, &ExchangeError{Err: cause, OrderWritten: true}
	}
	svc := New(store, &fakeLedger{})

	_, err := svc.Redeem(ctx, 1, 10, 1)
	if !errors.Is(err, cause) {
		t.Fatalf("Redeem() error = %v, want the original cause %v", err, cause)
	}
	if len(store.failures) != 1 {
		t.Fatalf("RecordFailure calls = %d, want 1", len(store.failures))
	}
	if store.failures[0].reason != cause.Error() {
		t.Fatalf("failure reason = %q, want %q", store.failures[0].reason, cause.Error())
	}
	if store.failures[0].req.Quantity != 1 || store.failures[0].req.Goods.ID != 10 {
		t.Fatalf("failure request mismatch: %+v", store.failures[0].req)
	}
}

func TestRedeemFailureReasonTruncated(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{
		goods:  map[int64]Goods{10: newTestGoods()},
		points: map[int64]int64{1: 1000},
	}
	long := strings.Repeat("x", 300)
	store.exchangeFn = func(_ context.Context, _ ExchangeRequest, _ Ledger) (Order, error) {
		return Order{}, &ExchangeError{Err: errors.New(long), OrderWritten: true}
	}
	svc := New(store, &fakeLedger{})

	_, _ = svc.Redeem(ctx, 1, 10, 1)
	if len(store.failures) != 1 {
		t.Fatalf("RecordFailure calls = %d, want 1", len(store.failures))
	}
	if n := len([]rune(store.failures[0].reason)); n != 255 {
		t.Fatalf("failure reason length = %d, want 255", n)
	}
}
