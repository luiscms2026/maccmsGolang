// Package vip implements the D08 「VIP 过期时点与组回退规则」 slice: the
// read-time effective-group computation and the expiry timing that v11 owns in
// UserAccessService::effectiveGroupIds / UserAccessService::primaryGroupId
// (app/common/service/UserAccessService.php) plus the data-hygiene selection
// of UserExpireVipService::run (app/common/service/UserExpireVipService.php).
//
// It is a pure, self-contained slice with no database, cache or network. The
// two reads v11 performs inside these methods — `user_group_map` rows for a
// user and that user's `vip_end_at` — are injected by the caller, so the
// member/groups and admin/service owners can wire this package to their
// storage without it depending on any ORM or schema. Persistence, Valkey
// caching and the HTTP/command adapters are out of scope (待联调).
//
// v11 semantic anchors:
//
//   - Effective groups (UserAccessService::effectiveGroupIds): a guest
//     (user_id <= 0) is always group 1; a signed-in user with no mapping row
//     is always group 2; free groups (group_id <= 2) are always effective;
//     paid groups (group_id > 2) are effective only while the user's
//     `vip_end_at` is strictly in the future; if that leaves nothing, fall
//     back to group 2.
//   - Expiry timing: `vip_end_at` is a second-precision MySQL `datetime` and
//     v11 compares it as the string `> date('Y-m-d H:i:s')` — so VIP is
//     active only while `vip_end_at > now` at whole-second granularity, and
//     expires the moment `now` reaches the stored second (`<=`). A NULL
//     `vip_end_at` is treated as expired.
//   - Primary group (UserAccessService::primaryGroupId): the mapping row with
//     the smallest `sort` (0 = primary); if it is not in the effective set
//     (its VIP expired), fall back to group 2. Guests stay group 1.
//   - `php think user:expire-vip` is pure data hygiene: it selects users who
//     hold a paid-group mapping whose `vip_end_at` is NULL or not in the
//     future and lets the caller delete the stale `user_group_map` rows
//     (group_id > 2). It does not affect the read-time decision above.
package vip

import "time"

// GuestGroupID is the group v11 fixes for guests (user_id <= 0).
// UserAccessService::GUEST_GROUP_ID.
const GuestGroupID uint16 = 1

// DefaultGroupID is the fallback group for signed-in users with no mapping,
// no effective paid group, or no effective primary group.
// UserAccessService::DEFAULT_GROUP_ID.
const DefaultGroupID uint16 = 2

// IsActive reports whether vipEndAt denotes an unexpired VIP at now. It
// mirrors v11's read-time comparison: active only when vipEndAt is non-nil and
// strictly after the whole second containing now (PHP
// `(string)$vipEndAt > date('Y-m-d H:i:s')`). The inverse (nil, equal, or
// before) is "expired".
//
// vipEndAt must carry second precision (MySQL `datetime`), and both values
// must be normalized to the same location by the caller — mirroring v11's
// single-process timezone where both the stored datetime and date() agree.
func IsActive(vipEndAt *time.Time, now time.Time) bool {
	if vipEndAt == nil {
		return false
	}
	return vipEndAt.After(now.Truncate(time.Second))
}

// EffectiveGroupIDs mirrors v11 UserAccessService::effectiveGroupIds: it
// computes the effective (usable) member-group id set for a user at now.
//
// mapped are the user's `user_group_map` group ids in stored order (the
// composite primary key (user_id, group_id) makes duplicates impossible).
// vipEndAt is the user's `vip_end_at`; nil means "not set", which is expired
// for paid groups. The result preserves mapped order for the surviving ids.
//
// Rules: userID == 0 -> [GuestGroupID]; empty mapped -> [DefaultGroupID];
// each mapped group is kept when group_id <= DefaultGroupID (free) or the VIP
// is active; if nothing survives, fall back to [DefaultGroupID].
func EffectiveGroupIDs(userID uint32, mapped []uint16, vipEndAt *time.Time, now time.Time) []uint16 {
	if userID == 0 {
		return []uint16{GuestGroupID}
	}
	if len(mapped) == 0 {
		return []uint16{DefaultGroupID}
	}

	vipActive := IsActive(vipEndAt, now)
	effective := make([]uint16, 0, len(mapped))
	for _, g := range mapped {
		if g <= DefaultGroupID || vipActive {
			effective = append(effective, g)
		}
	}
	if len(effective) == 0 {
		return []uint16{DefaultGroupID}
	}
	return effective
}

// Mapping is one user_group_map row as consumed by PrimaryGroupID. Sort is the
// v11 `sort` column (0 = primary group).
type Mapping struct {
	GroupID uint16
	Sort    uint16
}

// PrimaryGroupID mirrors v11 UserAccessService::primaryGroupId: the effective
// "main group" label shown on GET /api/auth/me. It takes the mapping row with
// the smallest Sort (ties resolve to first in input order; v11 leaves this
// unspecified under `ORDER BY sort ASC`) and falls back to DefaultGroupID when
// there is no mapping or that primary group is no longer effective (its VIP
// expired). Guests stay GuestGroupID.
//
// Note: like v11's code (not its doc comment), this uses EffectiveGroupIDs and
// therefore does not additionally filter by user_group.status — status is a
// group-definition concern applied later by the member/groups owner.
func PrimaryGroupID(userID uint32, mapped []Mapping, vipEndAt *time.Time, now time.Time) uint16 {
	if userID == 0 {
		return GuestGroupID
	}
	if len(mapped) == 0 {
		return DefaultGroupID
	}

	primary := mapped[0].GroupID
	minSort := mapped[0].Sort
	for _, m := range mapped[1:] {
		if m.Sort < minSort {
			minSort = m.Sort
			primary = m.GroupID
		}
	}

	ids := make([]uint16, len(mapped))
	for i, m := range mapped {
		ids[i] = m.GroupID
	}
	for _, id := range EffectiveGroupIDs(userID, ids, vipEndAt, now) {
		if id == primary {
			return primary
		}
	}
	return DefaultGroupID
}

// ExpiredUserIDs mirrors the selection half of v11 UserExpireVipService::run:
// given the distinct user ids that currently hold at least one paid-group
// mapping (user_group_map.group_id > 2), it returns those whose vip_end_at is
// nil or not after now — i.e. the users whose stale paid-group mappings the
// caller may physically delete. It returns nil when none are expired.
//
// mappedUserIDs must already be resolved to existing user rows: v11 selects
// them via whereIn('id', $mappedUserIds) against the user table, so an
// orphaned mapping row pointing at a deleted user is the caller's
// responsibility to exclude before calling. Under that contract the vipEndAt
// lookup resolves each existing user's vip_end_at, where a nil result means
// "vip_end_at is NULL" (expired for paid groups) rather than "user absent".
// A nil vipEndAt lookup func means "no user expired".
func ExpiredUserIDs(mappedUserIDs []uint32, vipEndAt func(userID uint32) *time.Time, now time.Time) []uint32 {
	if len(mappedUserIDs) == 0 || vipEndAt == nil {
		return nil
	}
	var out []uint32
	for _, id := range mappedUserIDs {
		if !IsActive(vipEndAt(id), now) {
			out = append(out, id)
		}
	}
	return out
}
