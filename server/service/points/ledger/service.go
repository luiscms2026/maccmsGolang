package ledger

import (
	"context"
	"strconv"
)

// Service implements the points ledger write slice. It is the only component
// allowed to change points / points_froze; all other modules (trade, task,
// seckill, coupon, invite…) reach it through Record / RecordNote / Freeze /
// Unfreeze / SettleFrozen.
type Service struct {
	store   Store
	config  ConfigProvider
	limiter RateLimiter
}

// Config is the resolved `points` config scope read for admin adjust, mirroring
// v11 ConfigService::get('points'). The three fields are the
// admin_adjust_* entries; query_range_max_days is out of scope for this slice.
type Config struct {
	// AdminAdjustMax is the per-adjustment absolute-delta cap
	// (config.points.admin_adjust_max, default 100000).
	AdminAdjustMax int
	// AdminAdjustRateMax / AdminAdjustRateWindow are the per-operator rate
	// limit (defaults 20 / 60s, domain points_admin_adjust, identity admin:<id>).
	AdminAdjustRateMax    int
	AdminAdjustRateWindow int
}

// ConfigProvider returns the resolved `points` config, read fresh per call. A
// nil provider yields the zero Config, which disables admin adjust (every delta
// fails validation) — a fail-closed default; production wires the real config.
type ConfigProvider func() Config

// RateLimiter is the injected cooldown limiter (v11 SocialRateLimiter::assert).
// Assert returns a non-nil error when the identity is over its window limit,
// which AdminAdjust maps to ErrTooManyRequests.
type RateLimiter interface {
	Assert(domain, identity string, max, window int) error
}

// noopLimiter is the nil-limiter fallback: never blocks (mirrors the gbook
// slice's no-op fallback; production must wire the real SocialRateLimiter).
type noopLimiter struct{}

func (noopLimiter) Assert(_, _ string, _, _ int) error { return nil }

// New returns a Service backed by store. A nil config disables admin adjust
// (fail-closed); a nil limiter never blocks. Production wires the resolved
// `points` config and the real SocialRateLimiter.
func New(store Store, config ConfigProvider, limiter RateLimiter) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if limiter == nil {
		limiter = noopLimiter{}
	}
	return &Service{store: store, config: config, limiter: limiter}
}

// Record writes one signed points change and returns the persisted entry.
// delta is signed (negative deducts). On a replay of an already-committed
// idempotency key it returns that row with IdempotentReplay=true and ignores
// the repeated delta.
//
// Errors (v11 machine codes): ErrBizTypeInvalid (points_biz_type_invalid),
// ErrValidation (validation_failed, delta==0), ErrNotFound (not_found),
// ErrInsufficientBalance (points_insufficient_balance).
func (s *Service) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (*Entry, error) {
	if !IsKnown(bizType) {
		return nil, ErrBizTypeInvalid
	}
	if delta == 0 {
		return nil, ErrValidation
	}

	res, err := s.store.ApplyDelta(ctx, DeltaOp{
		UID:            uid,
		BizType:        bizType,
		IdempotencyKey: BuildIdempotencyKey(bizType, uid, idempotencyKey),
		Delta:          delta,
		BizID:          bizID,
		Remark:         remark,
	})
	if err != nil {
		return nil, err
	}
	return withReplay(res), nil
}

// RecordNote writes a zero-delta note row (user.points untouched,
// balance_after = current balance), mirroring v11 recordNote() for invitation
// VIP and seckill-reward explanation rows. delta is fixed at 0; a replay
// returns the committed row with IdempotentReplay=true.
func (s *Service) RecordNote(ctx context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) (*Entry, error) {
	if !IsKnown(bizType) {
		return nil, ErrBizTypeInvalid
	}

	res, err := s.store.ApplyNote(ctx, NoteOp{
		UID:            uid,
		BizType:        bizType,
		IdempotencyKey: BuildIdempotencyKey(bizType, uid, idempotencyKey),
		BizID:          bizID,
		Remark:         remark,
	})
	if err != nil {
		return nil, err
	}
	return withReplay(res), nil
}

// Freeze moves amount from available points into frozen points with no ledger
// row (the value is only held in trust, not spent). amount must be positive.
func (s *Service) Freeze(ctx context.Context, uid, amount int64) error {
	if amount <= 0 {
		return ErrValidation
	}
	return s.store.Freeze(ctx, uid, amount)
}

// Unfreeze moves amount back from frozen to available points with no ledger row
// (the rejected withdrawal returns the money unchanged). amount must be
// positive; a frozen balance below amount returns ErrInternal (data
// inconsistency).
func (s *Service) Unfreeze(ctx context.Context, uid, amount int64) error {
	if amount <= 0 {
		return ErrValidation
	}
	return s.store.Unfreeze(ctx, uid, amount)
}

// SettleFrozen spends amount out of frozen points and writes one negative
// ledger row (the approved withdrawal is now a real economic event).
// user.points is unchanged; balance_after is its snapshot. amount must be
// positive. A frozen balance below amount returns ErrInternal.
func (s *Service) SettleFrozen(ctx context.Context, uid int64, bizType, idempotencyKey string, amount int64, bizID, remark string) (*Entry, error) {
	if !IsKnown(bizType) {
		return nil, ErrBizTypeInvalid
	}
	if amount <= 0 {
		return nil, ErrValidation
	}

	res, err := s.store.SettleFrozen(ctx, SettleOp{
		UID:            uid,
		BizType:        bizType,
		IdempotencyKey: BuildIdempotencyKey(bizType, uid, idempotencyKey),
		Amount:         amount,
		BizID:          bizID,
		Remark:         remark,
	})
	if err != nil {
		return nil, err
	}
	return withReplay(res), nil
}

// Balance returns the user's available points.
func (s *Service) Balance(ctx context.Context, uid int64) (int64, error) {
	return s.store.Balance(ctx, uid)
}

// IsReplay reports whether a successful Record/RecordNote/SettleFrozen with the
// same bizType + caller key has already committed, without locking (v11
// isReplay). It lets callers skip re-running side-effectful pre-checks (e.g.
// coupon validation) before a Record that would resolve to a replay anyway.
func (s *Service) IsReplay(ctx context.Context, bizType string, uid int64, idempotencyKey string) (bool, error) {
	e, err := s.store.FindByIdempotencyKey(ctx, BuildIdempotencyKey(bizType, uid, idempotencyKey))
	if err != nil {
		return false, err
	}
	return e != nil, nil
}

// AdminAdjust is the backend manual adjustment: rate limit the operator, cap
// the absolute delta, then Record with biz_type admin_adjust and biz_id =
// operator id. A zero or out-of-bound delta returns ErrValidation; an
// over-limit operator returns ErrTooManyRequests.
func (s *Service) AdminAdjust(ctx context.Context, adminID, targetUID, delta int64, remark, idempotencyKey string) (*Entry, error) {
	cfg := s.config()

	if err := s.limiter.Assert("points_admin_adjust", "admin:"+strconv.FormatInt(adminID, 10), cfg.AdminAdjustRateMax, cfg.AdminAdjustRateWindow); err != nil {
		return nil, ErrTooManyRequests
	}

	max := int64(cfg.AdminAdjustMax)
	if delta == 0 || delta > max || delta < -max {
		return nil, ErrValidation
	}

	return s.Record(ctx, targetUID, BizAdminAdjust, idempotencyKey, delta, strconv.FormatInt(adminID, 10), remark)
}

// withReplay surfaces a Result as the public entry, stamping IdempotentReplay.
func withReplay(res Result) *Entry {
	e := res.Entry
	e.IdempotentReplay = res.Replay
	return &e
}
