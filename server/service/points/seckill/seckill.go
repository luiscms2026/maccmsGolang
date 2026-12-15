// Package seckill implements the D18 「秒杀库存与每人限购序号」 slice: the
// two anti-oversell layers of the seckill purchase path (v11
// SeckillService::purchase / insertSeckillUserWithSeq,
// app/common/service/seckill/SeckillService.php:333-404).
//
// Layer 1 — conditional stock decrement: the caller must run
// `UPDATE seckill SET sold=sold+1 WHERE id=? AND sold<total` and treat 0
// affected rows as sold-out, never "select then decrement" (which would sell
// into negative stock under concurrency). Layer 2 — per-user limit via the
// three-column unique key `uk_seckill_user(seckill_id,user_id,seq)`: the
// seckill_user row is inserted with an atomically chosen seq (1..per_user),
// starting from max(existing seq)+1 and retrying the next slot on duplicate
// key, so `per_user > 1` allows several legal purchases per user while the
// unique key still rejects the (per_user+1)-th and concurrent duplicates.
// Both layers share one transaction: any failure rolls the stock increment
// back too, so a sold-but-not-issued intermediate state cannot persist.
//
// The slice is self-contained: persistence is expressed through the Store
// interface (the transaction owner) so a later GORM adapter plugs the
// `seckill` / `seckill_user` tables without touching this package. The points
// deduction (`seckill:{id}:{uid}:{seq}` idempotency key) and the vip_group
// extension are cross-domain effects consumed by the points-ledger and
// member slices; this package only produces the allocated seq and the
// idempotency key those effects need, and does not implement them.
package seckill

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// Sentinel errors mapped from v11 ErrorCode machine names
// (reference/raw/errors.tsv). Detail may be wrapped with %w where needed so
// callers can use errors.Is.
var (
	// ErrSeckillNotFound corresponds to v11 `seckill_not_found` (404): the
	// seckill id does not exist (purchase path uses this specific code, unlike
	// the admin CRUD path which uses the generic `not_found`).
	ErrSeckillNotFound = errors.New("seckill: seckill_not_found")
	// ErrSeckillNotActive corresponds to v11 `seckill_not_active` (422):
	// status != 1 or the current time is outside [start_at, end_at].
	ErrSeckillNotActive = errors.New("seckill: seckill_not_active")
	// ErrSeckillSoldOut corresponds to v11 `seckill_sold_out` (422): the
	// conditional stock update affected 0 rows (sold >= total).
	ErrSeckillSoldOut = errors.New("seckill: seckill_sold_out")
	// ErrSeckillLimitExceeded corresponds to v11 `seckill_limit_exceeded`
	// (422): the per-user purchase limit (per_user slots) is exhausted.
	ErrSeckillLimitExceeded = errors.New("seckill: seckill_limit_exceeded")
)

// Status is the activity status column (0=offline 1=online). Only status 1
// participates in listing and purchase (v11 where('status', 1)).
type Status int

// The two activity states.
const (
	StatusOffline Status = 0
	StatusOnline  Status = 1
)

// Seckill is the minimal view of a `seckill` row needed by the purchase rules.
// StartAt / EndAt are nil when unbounded (v11 stores NULL for "no limit",
// treated as always-started / never-ended).
type Seckill struct {
	ID          int64
	Status      Status
	StartAt     *time.Time
	EndAt       *time.Time
	Total       int64
	Sold        int64
	PerUser     int
	PricePoints int64
	// TargetType / TargetID / TargetLong are carried for cross-domain wiring
	// (vip_group extension); this slice does not act on them.
	TargetType string
	TargetID   int64
	TargetLong string
}

// Purchase is the result of a successful seckill purchase. Key is the caller
// key (v11 `seckill:{id}:{uid}:{seq}`) to pass as the idempotencyKey argument
// of ledger.Record / ledger.RecordNote (the ledger prefixes `{bizType}:{uid}:`
// itself). It carries the atomically allocated Seq so two purchases of the
// same activity by the same user do not collide.
type Purchase struct {
	SeckillID   int64
	UserID      int64
	Seq         int
	OrderCode   string
	PricePoints int64
	Key         string
}

// CanSell reports whether one more unit can be sold under the v11 stock rule
// `sold < total`. It is the pure form of layer 1; the Store's conditional
// update must evaluate the same predicate atomically against the current row.
func CanSell(sold, total int64) bool { return sold < total }

// NextSeq allocates the next free per-user seq slot, mirroring
// insertSeckillUserWithSeq: it starts at max(used)+1 and returns the first
// value in [max(used)+1, perUser] not already in used (the unique-key
// duplicate-retry loop). ok=false when every slot up to perUser is taken
// (seckill_limit_exceeded). used holds the seq values already taken for this
// (seckill_id, user_id); perUser is per_user (>= 1 in practice).
func NextSeq(used []int, perUser int) (int, bool) {
	usedSet := make(map[int]struct{}, len(used))
	maxSeq := 0
	for _, s := range used {
		usedSet[s] = struct{}{}
		if s > maxSeq {
			maxSeq = s
		}
	}
	for seq := maxSeq + 1; seq <= perUser; seq++ {
		if _, taken := usedSet[seq]; !taken {
			return seq, true
		}
	}
	return 0, false
}

// LimitReached reports whether a user who already purchased purchasedCount
// times has hit the per-user limit, mirroring v11 listActive's
// `count >= max(1, per_user)`.
func LimitReached(purchasedCount, perUser int) bool {
	if perUser < 1 {
		perUser = 1
	}
	return purchasedCount >= perUser
}

// dateTimeLayout is the SQL datetime string layout compared by v11
// (date('Y-m-d H:i:s') and the stored start_at/end_at strings).
const dateTimeLayout = "2006-01-02 15:04:05"

// WithinWindow reports whether now is inside the activity time window, where
// a nil bound is unbounded (v11 withinWindow: empty start_at means already
// started, empty end_at means never ended; both comparisons are inclusive).
// v11 compares second-resolution datetime strings, so sub-second precision on
// now must not exclude the final second of an inclusive end boundary (e.g.
// now=12:00:00.5 with end_at=12:00:00 is still inside in PHP).
func WithinWindow(startAt, endAt *time.Time, now time.Time) bool {
	nowStr := now.Format(dateTimeLayout)
	if startAt != nil && startAt.Format(dateTimeLayout) > nowStr {
		return false
	}
	if endAt != nil && nowStr > endAt.Format(dateTimeLayout) {
		return false
	}
	return true
}

// Active reports whether the activity is purchasable right now: status 1 and
// within the [start_at, end_at] window (v11 purchase's status check plus
// withinWindow).
func Active(status Status, startAt, endAt *time.Time, now time.Time) bool {
	return status == StatusOnline && WithinWindow(startAt, endAt, now)
}

// IdempotencyKey builds the caller-side idempotency key for a seckill purchase
// (v11 `seckill:{seckillId}:{userId}:{seq}`); the ledger prefixes it with
// `{bizType}:{uid}:`. The seq part is what keeps per_user>1 purchases of the
// same activity from colliding.
func IdempotencyKey(seckillID, userID int64, seq int) string {
	return "seckill:" + strconv.FormatInt(seckillID, 10) + ":" +
		strconv.FormatInt(userID, 10) + ":" + strconv.Itoa(seq)
}

// Store is the persistence boundary for the seckill purchase slice. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
// Reserve is the single transaction owner of the two anti-oversell layers.
type Store interface {
	// Find returns the seckill row, found=false when id is unknown.
	Find(ctx context.Context, id int64) (*Seckill, bool, error)
	// CountPurchases returns the number of successful purchase rows for
	// (seckillID, userID), used for the quick-fail pre-check and the list
	// endpoint's purchased_count/limit_reached.
	CountPurchases(ctx context.Context, seckillID, userID int64) (int, error)
	// Reserve atomically applies the two anti-oversell layers in one
	// transaction:
	//   1. conditional stock update `sold=sold+1 WHERE id=? AND sold<total`
	//      (0 affected rows -> ErrSeckillSoldOut);
	//   2. per-user seq allocation via uk(seckill_id,user_id,seq) starting at
	//      max(existing seq)+1 and retrying the next slot on duplicate key
	//      (no slot left -> ErrSeckillLimitExceeded).
	// On any failure the whole reserve, including the stock increment, is
	// rolled back. It returns the allocated seq on success.
	Reserve(ctx context.Context, seckillID, userID int64, perUser int, orderCode string) (int, error)
}

// Service implements the D18 seckill purchase slice.
type Service struct {
	store Store
	now   func() time.Time
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// Purchase runs the v11 seckill purchase decision: load the activity, reject
// not-found / not-active, quick-fail the per-user pre-check, then Reserve the
// two layers. It returns the allocated seq and the idempotency key the caller
// must hand to the points ledger (and, for vip_group targets, the member
// extension). The order code is produced by the caller (the trade-domain
// order-code generator), not here.
func (s *Service) Purchase(ctx context.Context, userID, seckillID int64, orderCode string) (*Purchase, error) {
	sk, found, err := s.store.Find(ctx, seckillID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrSeckillNotFound
	}
	if !Active(sk.Status, sk.StartAt, sk.EndAt, s.now()) {
		return nil, ErrSeckillNotActive
	}

	// Quick-fail pre-check (v11: not a concurrency guard, only saves one
	// transaction; the real guarantee is Reserve's unique-key allocation).
	if existing, err := s.store.CountPurchases(ctx, seckillID, userID); err != nil {
		return nil, err
	} else if existing >= sk.PerUser {
		return nil, ErrSeckillLimitExceeded
	}

	seq, err := s.store.Reserve(ctx, seckillID, userID, sk.PerUser, orderCode)
	if err != nil {
		return nil, err
	}

	return &Purchase{
		SeckillID:   seckillID,
		UserID:      userID,
		Seq:         seq,
		OrderCode:   orderCode,
		PricePoints: sk.PricePoints,
		Key:         IdempotencyKey(seckillID, userID, seq),
	}, nil
}
