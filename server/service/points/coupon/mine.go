package coupon

import (
	"context"
	"sort"
	"time"
)

// UserCoupon is a coupon_user row joined with the coupon display fields the
// mine list shows (券名/面值/门槛/start_at/end_at), exactly as the Store
// returns it for ListUserCoupons. Status is the stored coupon_user.status
// (0 未使用 / 1 已使用); the 2 已过期 state is derived by the service at query
// time from EndAt and never persisted.
type UserCoupon struct {
	ID       int64      // coupon_user.id
	CouponID int64      // coupon.id
	Status   int8       // stored coupon_user.status (0/1)
	Name     string     // coupon.name
	Value    string     // coupon.value (面值)
	MinPrice string     // coupon.min_price (门槛)
	StartAt  *time.Time // coupon.start_at
	EndAt    *time.Time // coupon.end_at
}

// MineItem is one claimed coupon as returned by ListMine: the coupon_user row
// id plus the coupon display fields, with the effective status — 0 未使用,
// 1 已使用 or 2 已过期. The 2 已过期 state is computed at query time from EndAt
// (an unused coupon whose end_at has passed reads as expired) and is never
// written back to the table, mirroring the v11 C state machine.
type MineItem struct {
	ID       int64
	CouponID int64
	Name     string
	Value    string
	MinPrice string
	Status   int8 // effective 0/1/2
	StartAt  *time.Time
	EndAt    *time.Time
}

// MinePage is the ListMine result {items, total}, mirroring the v11
// CouponService::myCoupons {items, total} shape.
type MinePage struct {
	Items []MineItem
	Total int
}

// effectiveCouponUserStatus derives the effective coupon_user.status at now:
// an already-used (1) or already-expired (2, defensive) row keeps its stored
// value, while an unused (0) row whose coupon end_at has passed reads as 2
// (已过期). It is the query-time expiry of the v11 C state machine — nothing is
// persisted.
func effectiveCouponUserStatus(stored int8, endAt *time.Time, now time.Time) int8 {
	switch stored {
	case CouponUserStatusUsed, CouponUserStatusExpired:
		return stored
	default: // CouponUserStatusUnused (0)
		if endAt != nil && endAt.Before(now) {
			return CouponUserStatusExpired
		}
		return CouponUserStatusUnused
	}
}

// ListMine returns the calling user's claimed coupons (GET /api/coupons/mine),
// mirroring v11 CouponService::myCoupons: every coupon_user row for uid, joined
// with the coupon 券名/面值/门槛/start_at/end_at, ordered by coupon_user.id
// descending and paginated with a 1-indexed page and perPage > 0. The status is
// the effective coupon_user state (0 未使用 / 1 已使用 / 2 已过期), with 2 derived
// at query time from EndAt rather than persisted. Only uid's own rows are
// returned — the Store query is scoped by user_id, so another user's coupons
// never surface.
func (s *Service) ListMine(ctx context.Context, uid int64, now time.Time, page, perPage int) (MinePage, error) {
	rows, err := s.store.ListUserCoupons(ctx, uid)
	if err != nil {
		return MinePage{}, err
	}

	items := make([]MineItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, MineItem{
			ID:       r.ID,
			CouponID: r.CouponID,
			Name:     r.Name,
			Value:    r.Value,
			MinPrice: r.MinPrice,
			Status:   effectiveCouponUserStatus(r.Status, r.EndAt, now),
			StartAt:  r.StartAt,
			EndAt:    r.EndAt,
		})
	}
	// v11 order('cu.id','desc'): newest claimed coupon first.
	sort.Slice(items, func(i, j int) bool { return items[i].ID > items[j].ID })

	return MinePage{Items: paginateMine(items, page, perPage), Total: len(items)}, nil
}

// paginateMine slices items for a 1-indexed page of perPage items (same
// semantics as paginate for the claimable list). A page past the end returns
// nil; page or perPage below 1 return nil.
func paginateMine(items []MineItem, page, perPage int) []MineItem {
	if page < 1 || perPage < 1 {
		return nil
	}
	start := (page - 1) * perPage
	if start >= len(items) {
		return nil
	}
	end := start + perPage
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}
