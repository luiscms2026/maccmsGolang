package upgrade

import "time"

// Group is the pricing-relevant subset of a user_group row the quotation
// slice needs. The activity_* fields are the decoded JSON maps of the
// activity_points / activity_start_at / activity_end_at columns (decoded by
// the adapter, mirroring v11 decodeJsonMap: invalid or empty JSON yields an
// empty map). activity_start_at / activity_end_at values are the SQL datetime
// strings ("2006-01-02 15:04:05"); the window comparison is lexicographic,
// exactly as v11 resolvePrice compares the raw strings.
type Group struct {
	ID              int    // user_group.id (smallint)
	Name            string // user_group.name
	Status          int    // 0=disabled 1=enabled
	PointsFree      int    // 0=no 1=yes
	PointsDay       int64
	PointsWeek      int64
	PointsMonth     int64
	PointsYear      int64
	ActivityPoints  map[string]int64
	ActivityStartAt map[string]string
	ActivityEndAt   map[string]string
}

// Purchasable reports whether the group may be bought for a duration: id >=
// MinPaidGroupID (guest/default groups 1..2 are not purchasable) and status
// enabled. The DB-miss case is reported by the GroupLoader as a nil group, so
// a Group reaching the pricing rules already exists; this still re-checks the
// "exists but disabled" and "id too low" branches, mirroring quotePrice.
func (g Group) Purchasable() bool {
	return g.ID >= MinPaidGroupID && g.Status == StatusEnabled
}

// pointsFor returns points_<duration> for a duration tier (0 for an unknown
// tier), mirroring v11 `(int) ($group['points_' . $duration] ?? 0)`.
func (g Group) pointsFor(duration string) int64 {
	switch duration {
	case DurationDay:
		return g.PointsDay
	case DurationWeek:
		return g.PointsWeek
	case DurationMonth:
		return g.PointsMonth
	case DurationYear:
		return g.PointsYear
	default:
		return 0
	}
}

// ResolvePrice is the authoritative pricing rule (v11 resolvePrice): a free
// group (points_free=1) costs 0; otherwise the activity price wins when the
// tier has an activity price > 0 and both its start and end are present and
// now falls within [start, end] (inclusive, lexicographic on the
// "2006-01-02 15:04:05" strings); otherwise the base tier price. A tier whose
// base and activity price are both 0 resolves to 0 ("not priced for this
// duration").
//
// The activity window mirrors v11 exactly: the activity price only applies
// when all three of activity_points[duration] > 0, activity_start_at[duration]
// and activity_end_at[duration] are present (a missing key is null and voids
// the window; an empty string key is present and participates in the
// comparison, same as PHP's `!== null`). now is compared via its
// DateTimeLayout rendering, which drops sub-second precision exactly like
// PHP's date('Y-m-d H:i:s').
func ResolvePrice(g Group, duration string, now time.Time) int64 {
	if g.PointsFree == PointsFreeYes {
		return 0
	}

	base := g.pointsFor(duration)

	act, hasAct := g.ActivityPoints[duration]
	start, hasStart := g.ActivityStartAt[duration]
	end, hasEnd := g.ActivityEndAt[duration]
	if hasAct && act > 0 && hasStart && hasEnd {
		nowStr := now.Format(DateTimeLayout)
		if start <= nowStr && nowStr <= end {
			return act
		}
	}

	return base
}

// QuoteResult is the quotePrice outcome: the group row and the payable points.
type QuoteResult struct {
	Group  Group
	Points int64
}

// Quote validates an already-loaded group + duration and returns the payable
// points, mirroring the price-resolution tail of v11 quotePrice. It returns
// ErrGroupUpgradeInvalid when the duration is unknown, the group is not
// purchasable, or the resolved price is below 1 (v11 rejects a price < 1 with
// group_upgrade_invalid). It performs no I/O.
//
// The full upgrade() (Service.Upgrade) reuses Quote via QuotePrice, so the two
// entry points share one authoritative pricing rule and both reject a price
// below 1 (including points_free groups and unpriced tiers) with
// group_upgrade_invalid — the S0900 slice requirement. (v11's own upgrade()
// zero-price-grants free groups per the v10 D93 ruling; that ruling is not
// applied here, where the spec pins 价<1 → group_upgrade_invalid.)
func Quote(g Group, duration string, now time.Time) (QuoteResult, error) {
	if DurationDays(duration) == 0 || !g.Purchasable() {
		return QuoteResult{}, ErrGroupUpgradeInvalid
	}
	points := ResolvePrice(g, duration, now)
	if points < 1 {
		return QuoteResult{}, ErrGroupUpgradeInvalid
	}
	return QuoteResult{Group: g, Points: points}, nil
}
