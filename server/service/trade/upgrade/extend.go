package upgrade

import "time"

// ExtendVipEndAt computes the new user.vip_end_at after granting days of a
// paid group, mirroring v11 GroupUpgradeService::applyGrant's date rule:
// base = max(now, current vip_end_at), then + days days, truncated to the
// second. An existing, still-valid expiry is **extended** (顺延), never reset;
// an absent or already-past expiry starts from now.
//
// currentVipEndAt is the user.vip_end_at value (nil when absent); days is the
// grant length from DurationDays (or any caller-supplied day count, as
// grantFree passes). The "still valid" comparison is lexicographic on the
// DateTimeLayout strings — currentVipEndAt is kept as the base only when its
// formatted string is strictly greater than now's formatted string, exactly
// like v11 `$currentVipEndAt > $now->format('Y-m-d H:i:s')`. Both times must
// therefore be wall-clock times in the same location as the stored datetime
// strings; the result is second-truncated so the adapter can persist it into
// the datetime column unchanged.
func ExtendVipEndAt(currentVipEndAt *time.Time, days int, now time.Time) time.Time {
	nowStr := now.Format(DateTimeLayout)
	base := now
	if currentVipEndAt != nil && currentVipEndAt.Format(DateTimeLayout) > nowStr {
		base = *currentVipEndAt
	}
	return base.AddDate(0, 0, days).Truncate(time.Second)
}
