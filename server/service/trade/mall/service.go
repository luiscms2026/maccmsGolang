package mall

import (
	"context"
	"errors"
	"strconv"
)

// BizMallRedeem is the v11 PointsBizTypeRegistry key the redeem deduction is
// recorded under (PointsBizTypeRegistry::MALL_REDEEM).
const BizMallRedeem = "mall_redeem"

// Ledger is the 18-domain points-ledger entry point consumed by this slice.
// The integrator wires the real PointsLedgerService here; until that lands,
// tests use a fake. Delta is the signed points change (negative = deduction);
// bizID is the human-readable business id, idempotencyKey is the value stored
// in points_log.uk_idempotency_key that makes a repeatable deduction return
// the first result instead of double-charging.
type Ledger interface {
	Record(ctx context.Context, userID int64, bizType, bizID string, delta int64, idempotencyKey, remark string) error
}

// LedgerArgs builds the 18-domain record arguments for a mall redeem
// deduction from the inserted order id, mirroring v11
// `record(MALL_REDEEM, 'mall_order:'.$orderId, -$totalPoints,
// (string)$orderId, '积分商城兑换：'.$name)`. The adapter calls this inside its
// transaction right after the order insert (when totalPoints > 0).
func LedgerArgs(orderID, totalPoints int64, goodsName string) (bizType, bizID string, delta int64, idempotencyKey, remark string) {
	id := strconv.FormatInt(orderID, 10)
	return BizMallRedeem, "mall_order:" + id, -totalPoints, id, "积分商城兑换：" + goodsName
}

// ExchangeRequest carries everything the atomic Exchange transaction needs:
// the goods snapshot (for snapshot/delivery), the quantity and the total
// points cost.
type ExchangeRequest struct {
	UserID   int64
	Goods    Goods
	Quantity int
	Points   int64
}

// ExchangeError wraps a failure of Store.Exchange. OrderWritten records whether
// the order row had already been inserted before the failure — v11's
// `$pendingOrder !== null` — which is what decides whether the service records
// a status=2 failed order after the transaction rolls back. A stock
// insufficiency happens before the insert, so it carries OrderWritten=false and
// leaves no failed order; a points-deduction race or delivery failure happens
// after the insert, so it carries OrderWritten=true.
type ExchangeError struct {
	Err          error
	OrderWritten bool
}

func (e *ExchangeError) Error() string { return e.Err.Error() }
func (e *ExchangeError) Unwrap() error { return e.Err }

// Store is the persistence boundary for the redeem slice. A GORM adapter
// implements it in production; test doubles back the unit tests.
type Store interface {
	// Goods loads a mall_goods row by id. A missing row returns
	// ErrGoodsUnavailable. The returned row keeps its real status so the
	// service can apply the on-shelf check (v11 keeps "not found" and
	// "off-shelf" as one merged code, but only "not found" is a DB miss).
	Goods(ctx context.Context, id int64) (Goods, error)
	// UserPoints loads the user's current available points for the
	// pre-transaction balance pre-check (v11 reads user.points).
	UserPoints(ctx context.Context, userID int64) (int64, error)
	// Exchange runs the atomic four-step transaction and returns the saved
	// order. Inside one transaction it must, in order:
	//   1. conditionally decrement stock by req.Quantity (WHERE stock >=
	//      quantity); 0 rows changed → return ErrStockInsufficient
	//      (OrderWritten=false);
	//   2. insert the order row (status from DeliveryStatus of the delivery
	//      result computed in step 4, but the row is inserted before the
	//      deduction so its id exists for the idempotency key);
	//   3. when req.Points > 0, deduct through ledger via LedgerArgs; a
	//      failure here must roll back and report OrderWritten=true;
	//   4. deliver (vip/card/download_quota auto-deliver, entity stays nil);
	//      a delivery failure must roll back and report OrderWritten=true.
	// On any post-insert failure the transaction must roll back stock, points
	// and the order row, then report the failure wrapped in *ExchangeError with
	// OrderWritten=true so the service can record the failed order.
	Exchange(ctx context.Context, req ExchangeRequest, ledger Ledger) (Order, error)
	// RecordFailure writes a status=2 order for a rolled-back exchange (v11
	// recordFailedOrder). It must never mask the original exchange error: the
	// service ignores its error, and the adapter may log-and-swallow.
	RecordFailure(ctx context.Context, req ExchangeRequest, reason string) error
}

// Service implements the D09 mall redemption slice.
type Service struct {
	store  Store
	ledger Ledger
}

// New returns a Service backed by the given store and 18-domain ledger.
func New(store Store, ledger Ledger) *Service {
	return &Service{store: store, ledger: ledger}
}

// Redeem exchanges goodsID × quantity for a user. It mirrors v11
// MallOrderService::redeem: validate quantity, load and validate the goods,
// pre-check the balance, then run the atomic exchange. A pre-transaction
// failure (validation / balance) leaves no order; a post-insert exchange
// failure records a status=2 failed order (and never masks the original
// error). Returns the saved order on success.
func (s *Service) Redeem(ctx context.Context, userID, goodsID int64, quantity int) (*Order, error) {
	if quantity < 1 {
		return nil, ErrInvalidQuantity
	}

	goods, err := s.store.Goods(ctx, goodsID)
	if err != nil {
		return nil, err
	}
	if err := ValidateRedeem(goods, quantity); err != nil {
		return nil, err
	}

	total := TotalPoints(goods.Points, quantity)
	balance, err := s.store.UserPoints(ctx, userID)
	if err != nil {
		return nil, err
	}
	if balance < total {
		return nil, ErrPointsInsufficient
	}

	req := ExchangeRequest{UserID: userID, Goods: goods, Quantity: quantity, Points: total}
	order, err := s.store.Exchange(ctx, req, s.ledger)
	if err != nil {
		var xerr *ExchangeError
		if errors.As(err, &xerr) {
			if xerr.OrderWritten {
				// Rollback already happened; record the visible failure order.
				// v11 treats this write as best-effort and keeps the original
				// error as the response.
				_ = s.store.RecordFailure(ctx, req, TruncateRemarks(xerr.Err.Error()))
			}
			return nil, xerr.Err
		}
		return nil, err
	}

	return &order, nil
}
