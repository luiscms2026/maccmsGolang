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
// `seckill` / `seckill_user` tables without touching this package.
//
// The points deduction and the vip_group extension are wired through the
// Ledger and Vip boundaries (see purchase.go): with NewWithLedger, Purchase
// records the seckill_purchase deduction for `price_points > 0` (idempotency
// key `seckill:{id}:{uid}:{seq}` — the seq keeps per_user>1 purchases from
// colliding) and, for `vip_group` targets, extends the membership and writes
// the 0-point seckill_reward note. When the Store also implements
// BeginPurchaser those writes share one transaction with Reserve, so a
// deduction/vip failure rolls the stock increment and seq allocation back
// (v11 Db::transaction); New(store) keeps the reservation-only behavior for
// adapters that only exercise the anti-oversell layers.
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
	// VipEndAt is the renewed vip_end_at (Y-m-d H:i:s) for vip_group targets;
	// empty for non-vip_group purchases (mirrors v11's null vip_end_at).
	VipEndAt string
	// BalanceAfter is the user's points balance after the deduction. It is nil
	// when price_points == 0 (no deduction happened).
	BalanceAfter *int64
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

// Business-type constants for the two ledger rows this slice records, mirroring
// v11 PointsBizTypeRegistry::SECKILL_PURCHASE / SECKILL_REWARD (same values as
// the ledger package's BizSeckillPurchase / BizSeckillReward — the integrator
// wires them together).
const (
	// BizTypeSeckillPurchase is the points business type for the seckill
	// purchase deduction (negative delta = price_points).
	BizTypeSeckillPurchase = "seckill_purchase"
	// BizTypeSeckillReward is the points business type for the vip_group
	// benefit note (a zero-delta row; biz_type differs from the deduction so
	// the shared `seckill:{id}:{uid}:{seq}` idempotency key never collides).
	BizTypeSeckillReward = "seckill_reward"
)

// TargetTypeVipGroup is the v11 target_type value that triggers the membership
// extension (SeckillService::purchase's `target_type === 'vip_group'` branch).
const TargetTypeVipGroup = "vip_group"

// seckillPurchaseRemark is the ledger remark for the deduction row (v11
// SeckillService::purchase passes the fixed string '秒杀购买').
const seckillPurchaseRemark = "秒杀购买"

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

// Ledger is the boundary to the points ledger (v11 PointsLedgerService::record
// / recordNote, the single entry point for any points mutation). The seckill
// slice records the seckill_purchase deduction and, for vip_group targets, the
// seckill_reward note row. The integrator wires ledger.Service here (its
// Record / RecordNote have the same parameter lists but return (*Entry, error),
// so the bridge extracts Entry.BalanceAfter for the Record int64 return and
// discards the note entry).
type Ledger interface {
	// Record writes one signed points ledger entry and returns the user's
	// resulting balance. delta is negative for the seckill deduction.
	// idempotencyKey is the caller-scoped key (the ledger prefixes bizType:uid
	// itself).
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (balanceAfter int64, err error)
	// RecordNote writes a zero-delta note row (balance untouched). The note's
	// persisted entry is discarded by this slice.
	RecordNote(ctx context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) error
}

// Vip is the boundary to the member-group extension (v11 SeckillService::
// extendVip): renew the member's vip_end_at for the group and duration and
// upsert the user_group_map row. The integrator wires the member/trade grant
// here. A missing or disabled group must fail with the v11 group_upgrade_invalid
// machine code so the whole purchase rolls back.
type Vip interface {
	// ExtendVip renews membership for uid in groupID for the v11 duration tier
	// (day/week/month/year). It returns the new vip_end_at (Y-m-d H:i:s) and
	// the group's name (for the note remark).
	ExtendVip(ctx context.Context, uid, groupID int64, duration string) (vipEndAt, groupName string, err error)
}

// PurchaseTx is the atomic write unit for one purchase. It binds the two-layer
// reservation (Reserve), the points deduction (Record), the vip_group extension
// (ExtendVip) and the benefit note (RecordNote) into one transaction so they
// all commit together or roll back together — mirroring v11 purchase()'s
// Db::transaction around sold+1, the seckill_user insert, the ledger record,
// extendVip and recordNote. A GORM adapter implements it as a single *gorm.DB
// transaction spanning seckill / seckill_user / points_log / user / user_group
// / user_group_map; tests use an in-memory implementation with a rollback
// snapshot.
//
// Reserve, Record, RecordNote and ExtendVip carry the same contracts as
// Store.Reserve, Ledger.Record/RecordNote and Vip.ExtendVip respectively;
// Commit/Rollback finalize the transaction. After Commit or Rollback the
// transaction must not be used again.
type PurchaseTx interface {
	Reserve(ctx context.Context, seckillID, userID int64, perUser int, orderCode string) (int, error)
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (balanceAfter int64, err error)
	RecordNote(ctx context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) error
	ExtendVip(ctx context.Context, uid, groupID int64, duration string) (vipEndAt, groupName string, err error)
	Commit() error
	Rollback() error
}

// BeginPurchaser is an optional Store capability. When a Store also implements
// BeginPurchaser, Service.Purchase runs the reservation, the points deduction
// and the vip_group extension inside one PurchaseTx, so a deduction/vip failure
// rolls the stock increment and the seq allocation back (the v11 atomicity
// contract). Stores that do not implement it keep the legacy two-call path
// (Store.Reserve then Ledger.Record/RecordNote), where the adapter must bind
// both calls into one transaction itself.
type BeginPurchaser interface {
	// BeginPurchase starts a fresh purchase transaction. Each purchase gets its
	// own transaction; a concurrent purchase uses a different one.
	BeginPurchase(ctx context.Context) (PurchaseTx, error)
}

// Service implements the D18 seckill purchase slice.
type Service struct {
	store  Store
	ledger Ledger // nil → reservation-only (pre-wiring behavior)
	vip    Vip    // used only for vip_group targets
	now    func() time.Time
}

// New returns a Service backed by the given store with no ledger or vip wiring:
// Purchase then only reserves stock and seq and returns the idempotency key
// (the pre-wiring anti-oversell behavior, kept for the existing integration
// adapter). For the full purchase semantics — the points deduction and the
// vip_group membership extension — use NewWithLedger.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// NewWithLedger returns a Service that also wires the points deduction through
// ledger and the vip_group membership extension through vip. When the store
// implements BeginPurchaser the deduction/vip writes are atomic with the
// reservation (a failure rolls stock and seq back); otherwise the service runs
// the legacy non-atomic path and the adapter must bind the calls into one
// transaction itself.
func NewWithLedger(store Store, ledger Ledger, vip Vip) *Service {
	return &Service{store: store, ledger: ledger, vip: vip, now: time.Now}
}

// Purchase runs the v11 seckill purchase decision: load the activity, reject
// not-found / not-active, quick-fail the per-user pre-check, then reserve the
// two anti-oversell layers and — when a ledger is wired — deduct price_points
// and (for vip_group targets) extend the membership and write the benefit note.
// The order code is produced by the caller (the trade-domain order-code
// generator), not here.
//
// With a BeginPurchaser store the reservation, deduction, extension and note
// share one transaction, so a deduction/vip failure rolls the stock increment
// and seq allocation back (v11 Db::transaction). Without one, Reserve commits
// independently and the adapter must bind the ledger write into the same
// transaction itself (see legacyPurchaseWriter).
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

	var tx PurchaseTx
	if bp, ok := s.store.(BeginPurchaser); ok {
		tx, err = bp.BeginPurchase(ctx)
		if err != nil {
			return nil, err
		}
	} else {
		tx = legacyPurchaseWriter{store: s.store, ledger: s.ledger, vip: s.vip}
	}
	return s.purchaseWithTx(ctx, tx, userID, sk, orderCode)
}
