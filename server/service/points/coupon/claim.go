package coupon

import (
	"context"
	"time"
)

// Machine codes returned by the claim slice, mirroring v11 ErrorCode strings.
// The HTTP adapter maps them 1:1: coupon_not_found → 404, coupon_not_available
// and coupon_limit_exceeded → 422.
const (
	// CodeCouponNotFound mirrors v11 `coupon_not_found` (404): the coupon id
	// does not exist (the claim path uses this specific code, not the generic
	// `not_found` used by the admin CRUD path).
	CodeCouponNotFound = "coupon_not_found"
	// CodeCouponNotAvailable mirrors v11 `coupon_not_available` (422): the
	// coupon is disabled, outside its validity window, or its inventory is
	// exhausted (the conditional update affected 0 rows).
	CodeCouponNotAvailable = "coupon_not_available"
	// CodeCouponLimitExceeded mirrors v11 `coupon_limit_exceeded` (422): the
	// per-user claim limit is reached — every per_user seq slot of the
	// three-column unique key uk_coupon_user(coupon_id,user_id,seq) is taken.
	CodeCouponLimitExceeded = "coupon_limit_exceeded"
)

// Sentinel errors for the claim slice. They are *Error values so Code(err)
// returns the v11 machine code and errors.Is(err, ErrCouponXxx) matches the
// sentinel (including through %w wrapping).
var (
	// ErrCouponNotFound corresponds to v11 `coupon_not_found` (404).
	ErrCouponNotFound = &Error{Code: CodeCouponNotFound}
	// ErrCouponNotAvailable corresponds to v11 `coupon_not_available` (422).
	ErrCouponNotAvailable = &Error{Code: CodeCouponNotAvailable}
	// ErrCouponLimitExceeded corresponds to v11 `coupon_limit_exceeded` (422).
	ErrCouponLimitExceeded = &Error{Code: CodeCouponLimitExceeded}
)

// coupon_user.status values (coupon_user.status column). 0 未使用 is written on
// claim; 1 已使用 is written by the trade-domain 核销 path; 2 已过期 is derived
// at query time from coupon.end_at (see ListMine) and is never persisted —
// v11 never writes status=2 to coupon_user.
const (
	// CouponUserStatusUnused is 0: 未使用.
	CouponUserStatusUnused int8 = 0
	// CouponUserStatusUsed is 1: 已使用.
	CouponUserStatusUsed int8 = 1
	// CouponUserStatusExpired is 2: 已过期 (query-time derived, not persisted).
	CouponUserStatusExpired int8 = 2
)

// IssuedCoupon is a newly issued coupon_user row returned by Claim. Status is
// always CouponUserStatusUnused (0, 未使用) on issue; OrderID/OrderCode are
// filled by the later trade-domain 核销 path, not here.
type IssuedCoupon struct {
	ID        int64
	CouponID  int64
	UserID    int64
	Seq       int
	Status    int8
	CreatedAt time.Time
}

// nextSeq allocates the next free per-user seq slot for a (coupon_id, user_id)
// pair, mirroring v11 insertCouponUserWithSeq: it starts at max(used)+1 and
// returns the first value in [max(used)+1, perUser] not already in used (the
// unique-key duplicate-retry loop). ok=false when every slot up to perUser is
// taken (coupon_limit_exceeded). used holds the seq values already issued for
// this (coupon_id, user_id); perUser is per_user (>= 1 in practice).
func nextSeq(used []int, perUser int) (int, bool) {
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

// Claim issues one coupon_user row for userID against couponID, mirroring v11
// CouponService::claim (app/common/service/coupon/CouponService.php:367-401)
// and its insertCouponUserWithSeq helper (:429-458):
//
//  1. the coupon must exist (else coupon_not_found) and be enabled and inside
//     its validity window (else coupon_not_available) — the window test is the
//     shared WithinWindow from coupon.go;
//  2. a quick-fail per_user pre-check (not a concurrency guard — it only saves
//     one transaction; the real guarantee is Reserve's unique-key allocation);
//  3. the Store.Reserve transaction: conditional update
//     `received=received+1 WHERE id=? AND (total=0 OR received<total)` (0
//     affected rows → coupon_not_available) followed by the per-user seq
//     allocation insert with the uk(coupon_id,user_id,seq) duplicate-key retry
//     (no slot left → coupon_limit_exceeded); any failure rolls the received
//     increment back too.
//
// It returns the issued coupon_user row (status 0, 未使用). The now argument
// is both the window test instant and the coupon_user.created_at timestamp
// (v11 date('Y-m-d H:i:s')).
func (s *Service) Claim(ctx context.Context, userID, couponID int64, now time.Time) (*IssuedCoupon, error) {
	c, err := s.store.Get(ctx, couponID)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrCouponNotFound
	}
	if c.Status != StatusEnabled || !WithinWindow(c.StartAt, c.EndAt, now) {
		return nil, ErrCouponNotAvailable
	}

	// Quick-fail pre-check (v11: 只是省一次事务, 不是并发防线).
	if existing, err := s.store.CountClaims(ctx, couponID, userID); err != nil {
		return nil, err
	} else if existing >= c.PerUser {
		return nil, ErrCouponLimitExceeded
	}

	return s.store.Reserve(ctx, couponID, userID, c.PerUser, now)
}
