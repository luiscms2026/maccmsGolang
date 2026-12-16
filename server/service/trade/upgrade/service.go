package upgrade

import (
	"context"
	"time"
)

// GroupLoader is the persistence boundary for the quotation slice. The
// integrator implements FindPurchasable against user_group; tests use an
// in-memory double. It is the only storage dependency of the quote path —
// nothing here writes.
type GroupLoader interface {
	// FindPurchasable loads a user_group row by id restricted to status=1
	// (mirroring v11 `where('id', id)->where('status', 1)`). A missing or
	// disabled row returns (nil, nil).
	FindPurchasable(ctx context.Context, groupID int) (*Group, error)
}

// BizTypeGroupUpgrade is the v11 PointsBizTypeRegistry key the group-upgrade
// deduction is recorded under (PointsBizTypeRegistry::GROUP_UPGRADE).
const BizTypeGroupUpgrade = "group_upgrade"

// Ledger is the 18-domain points-ledger entry point consumed by the upgrade
// transaction. The integrator wires the real PointsLedgerService; tests use a
// fake (or the real ledger via a thin adapter). Its errors
// (points_insufficient_balance, not_found, …) are propagated verbatim by this
// package and are the 18-domain's to map, not this package's.
type Ledger interface {
	// Record writes one signed points change keyed idempotently by
	// idempotencyKey (the caller's scope-unique key; the 18-domain prefixes the
	// biz type and uid). It returns the committed row and whether the key had
	// already committed (Replayed=true — no deduction happened this call).
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (LedgerRecord, error)
}

// LedgerRecord is the outcome of a ledger deduction for the upgrade flow: the
// committed points_log row id and whether the idempotency key already existed
// (a replay).
type LedgerRecord struct {
	// ID is the committed points_log row id (the original row on a replay).
	ID int64
	// Replayed is true when the idempotency key had already committed: no
	// points were deducted this call and the upgrade must not extend
	// vip_end_at again.
	Replayed bool
}

// CommissionHook is the nullable invite-commission trigger (v11
// InviteCommissionService::distributeIfEnabled(userId, ledgerId, feePoints)).
// It is invoked at most once per upgrade — only after a fresh (non-replay)
// deduction — and a nil hook skips the call entirely. Its error is swallowed:
// a commission failure never affects the upgrade (v10 reward() default
// strict=false semantics). The hook is NOT part of this slice's acceptance
// (待联调); the integrator wires the real distribution later.
type CommissionHook interface {
	// DistributeIfEnabled triggers the three-level consumption commission for
	// a freshly charged upgrade. ledgerID is the committed points_log row id;
	// feePoints is the actually-charged points (the post-discount amount).
	DistributeIfEnabled(ctx context.Context, userID int64, ledgerID int64, feePoints int64) error
}

// UpgradeRequest carries the validated inputs for the atomic upgrade
// transaction. It is produced by Service.Upgrade from a successful quote and
// consumed by Store.Upgrade.
type UpgradeRequest struct {
	UserID         int64
	GroupID        int
	Duration       string
	Days           int
	Points         int64
	IdempotencyKey string
	Now            time.Time
}

// UpgradeOutcome is the result of one committed upgrade transaction.
type UpgradeOutcome struct {
	// VipEndAt is the user's vip_end_at after the grant, or the unchanged
	// current value when the idempotency key replayed.
	VipEndAt time.Time
	// Replayed is true when the ledger deduction hit an already-committed key:
	// no points were deducted and vip_end_at was not extended again.
	Replayed bool
	// Points is the charged amount echoed back (v11 upgrade() reports the
	// price even on a replay).
	Points int64
	// LedgerID is the committed points_log row id (the original row on a
	// replay); 0 when Points==0 (no ledger write). It is the id handed to the
	// commission hook after a fresh deduction.
	LedgerID int64
}

// UpgradeResult is the public outcome of a committed upgrade, mirroring the
// v11 upgrade() response body minus the out-of-scope coupon_id:
// {group_id, duration, points, vip_end_at}.
type UpgradeResult struct {
	GroupID  int
	Duration string
	Points   int64
	VipEndAt time.Time
}

// Service implements the D09 group-upgrade quotation (v11
// GroupUpgradeService::quotePrice) and, once the transaction dependencies are
// wired, the full upgrade transaction (v11 GroupUpgradeService::upgrade).
type Service struct {
	loader     GroupLoader
	store      Store
	ledger     Ledger
	commission CommissionHook
}

// New returns a Service backed by loader, wired for the quotation path only.
// QuotePrice performs no writes and never touches the ledger. To run the
// upgrade transaction, use NewUpgrade.
func New(loader GroupLoader) *Service {
	return &Service{loader: loader}
}

// NewUpgrade returns a Service with the full upgrade transaction wired: the
// quotation loader, the persistence Store (the single-transaction owner), the
// 18-domain Ledger and the nullable commission hook. store and ledger must be
// non-nil; hook may be nil (commission skipped).
func NewUpgrade(loader GroupLoader, store Store, ledger Ledger, hook CommissionHook) *Service {
	return &Service{loader: loader, store: store, ledger: ledger, commission: hook}
}

// QuotePrice mirrors v11 quotePrice(groupId, duration): an unknown duration or
// a group id below MinPaidGroupID fails with ErrGroupUpgradeInvalid before any
// lookup; a missing/disabled group fails the same way; a resolved price below
// 1 fails too. On success it returns the group and the payable points.
func (s *Service) QuotePrice(ctx context.Context, groupID int, duration string, now time.Time) (QuoteResult, error) {
	if DurationDays(duration) == 0 || groupID < MinPaidGroupID {
		return QuoteResult{}, ErrGroupUpgradeInvalid
	}

	g, err := s.loader.FindPurchasable(ctx, groupID)
	if err != nil {
		return QuoteResult{}, err
	}
	if g == nil {
		return QuoteResult{}, ErrGroupUpgradeInvalid
	}

	return Quote(*g, duration, now)
}

// Upgrade implements v11 GroupUpgradeService::upgrade (the in-scope subset:
// no scene=vip coupon). It validates the required idempotency_key, quotes the
// group+duration (rejecting unknown duration, group < 3 and price < 1 with
// group_upgrade_invalid, exactly as quotePrice), then runs the atomic
// transaction: deduct points through the 18-domain ledger, and on a fresh
// deduction applyGrant extends user.vip_end_at (顺延, never reset) and ensures
// the user_group_map row. A replay of an already-committed idempotency key
// deducts nothing and extends nothing (it returns the current vip_end_at).
// The nullable commission hook is fired at most once, only after a fresh
// deduction, and its error is swallowed.
func (s *Service) Upgrade(ctx context.Context, userID int64, groupID int, duration, idempotencyKey string, now time.Time) (UpgradeResult, error) {
	if idempotencyKey == "" {
		return UpgradeResult{}, ErrIdempotencyKeyRequired
	}
	if s.store == nil || s.ledger == nil {
		return UpgradeResult{}, ErrNotWired
	}

	quote, err := s.QuotePrice(ctx, groupID, duration, now)
	if err != nil {
		return UpgradeResult{}, err
	}

	req := UpgradeRequest{
		UserID:         userID,
		GroupID:        quote.Group.ID,
		Duration:       duration,
		Days:           DurationDays(duration),
		Points:         quote.Points,
		IdempotencyKey: idempotencyKey,
		Now:            now,
	}

	out, err := s.store.Upgrade(ctx, req, s.ledger)
	if err != nil {
		return UpgradeResult{}, err
	}

	// Commission only on a fresh (non-replay) deduction; a nil hook skips;
	// its error is swallowed (v10 reward() strict=false semantics).
	if !out.Replayed && out.Points > 0 && s.commission != nil {
		_ = s.commission.DistributeIfEnabled(ctx, userID, out.LedgerID, out.Points)
	}

	return UpgradeResult{
		GroupID:  groupID,
		Duration: duration,
		Points:   out.Points,
		VipEndAt: out.VipEndAt,
	}, nil
}
