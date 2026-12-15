// Package groups implements the D08 「会员组有效期边界」 storage slice: it
// wires the pure read-time / expiry / primary-group rules of the member/vip
// package to the `user` / `user_group_map` tables, and adds the one write-time
// boundary that vip does not own — the `user_vip_end_at_must_future` guard of
// v11 AdminUserService::updateGroups (app/common/service/AdminUserService.php:
// 394-413).
//
// v11 semantic anchors (all effective-group / expiry / fall-back computation is
// delegated to member/vip, whose doc lists the exact PHP line anchors):
//
//   - Read-time effective groups: a guest (user_id == 0) is group 1; a
//     signed-in user with no `user_group_map` row is group 2; free groups
//     (group_id <= 2) are always effective; paid groups (group_id > 2) are
//     effective only while `user.vip_end_at` is strictly in the future; if
//     nothing survives, fall back to group 2.
//   - Write-time guard (this package): assigning a paid group requires a
//     non-nil `vip_end_at` strictly after now, otherwise
//     `user_vip_end_at_must_future` (ErrorCode::UserVipEndAtMustFuture,
//     issue #1355).
//   - `php think user:expire-vip` is idempotent data hygiene: delete paid-group
//     mappings (`group_id > 2`) whose owning user's `vip_end_at` is NULL or not
//     in the future. It never affects the read-time decision.
//
// Persistence is expressed through the Store interface so a later GORM adapter
// can plug the tables without touching this package. Tests run against the
// in-memory store with synthetic values only; no database, network or real
// data is involved.
package groups

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// CodeVIPEndAtMustFuture is the 422 machine code for assigning a paid group
// without a non-expired vip_end_at (v11 ErrorCode::UserVipEndAtMustFuture,
// issue #1355).
const CodeVIPEndAtMustFuture = "user_vip_end_at_must_future"

// ErrVIPEndAtMustFuture is returned by RequireFutureVIPEndAt when a paid group
// is present but the effective vip_end_at is nil or not strictly after now.
var ErrVIPEndAtMustFuture = errors.New("member/groups: user_vip_end_at_must_future")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrVIPEndAtMustFuture):
		return CodeVIPEndAtMustFuture
	default:
		return ""
	}
}

// HasPaidGroup reports whether groupIDs contains any paid group
// (id > vip.DefaultGroupID).
func HasPaidGroup(groupIDs []uint16) bool {
	for _, gid := range groupIDs {
		if gid > vip.DefaultGroupID {
			return true
		}
	}
	return false
}

// RequireFutureVIPEndAt enforces the write-time validity boundary of v11
// AdminUserService::updateGroups (AdminUserService.php:394-413): when groupIDs
// contains a paid group, vipEndAt must be non-nil and strictly after now,
// otherwise it returns ErrVIPEndAtMustFuture. A free-only assignment passes
// regardless of vipEndAt. The boundary test is delegated to vip.IsActive —
// the same exclusive `vip_end_at > now` predicate the read path uses, which is
// byte-for-byte equivalent to PHP's `strtotime($vipEndAt) <= time()` once the
// value is a second-precision datetime.
func RequireFutureVIPEndAt(groupIDs []uint16, vipEndAt *time.Time, now time.Time) error {
	if !HasPaidGroup(groupIDs) {
		return nil
	}
	if !vip.IsActive(vipEndAt, now) {
		return ErrVIPEndAtMustFuture
	}
	return nil
}

// Store is the persistence boundary for the member-group validity slice. A
// GORM adapter implements it in production over the `user` / `user_group_map`
// tables; MemoryStore backs tests and local dev.
type Store interface {
	// MappedGroupIDs returns the user's `user_group_map.group_id` list in
	// storage order (v11 `column('group_id')` has no explicit ORDER BY).
	MappedGroupIDs(ctx context.Context, userID uint32) ([]uint16, error)
	// VipEndAt returns the user's `user.vip_end_at`, or nil when the row is
	// absent or the column is NULL. The adapter must normalize the value to
	// the same location it normalizes `now` to (see vip.IsActive).
	VipEndAt(ctx context.Context, userID uint32) (*time.Time, error)
	// PaidMappedUserIDs returns the distinct user ids that hold at least one
	// paid group mapping (group_id > vip.DefaultGroupID), mirroring v11
	// UserExpireVipService::run step 1.
	PaidMappedUserIDs(ctx context.Context) ([]uint32, error)
	// DeletePaidMappings deletes the user_group_map rows where group_id >
	// vip.DefaultGroupID and user_id is in userIDs, returning the deleted row
	// count (v11 UserExpireVipService::run step 3).
	DeletePaidMappings(ctx context.Context, userIDs []uint32) (int64, error)
}

// UserExistence is an optional Store capability. v11 UserExpireVipService::run
// selects the expired ids from the `user` table (whereIn('id', $mappedUserIds)),
// so a paid mapping whose owning `user` row is absent (an orphan
// `user_group_map` row) is never deleted — only rows of users that exist in
// `user` are candidates. A Store that can distinguish an absent user row from
// a NULL vip_end_at implements UserExists; ExpireVIP uses it when present to
// skip orphan mappings. Stores without it keep the historical behavior (a nil
// vip_end_at is treated as expired).
type UserExistence interface {
	UserExists(ctx context.Context, userID uint32) (bool, error)
}

// Service wires the member-group validity rules to a Store.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// EffectiveGroupIDs loads the user's mapped group ids and — only when a paid
// group is present, mirroring v11's lazy `user.vip_end_at` query — the user's
// vip_end_at, then applies vip.EffectiveGroupIDs.
func (s *Service) EffectiveGroupIDs(ctx context.Context, userID uint32, now time.Time) ([]uint16, error) {
	// Mirror v11 UserAccessService::effectiveGroupIds: guests short-circuit to
	// group 1 before touching user_group_map/user.vip_end_at at all.
	if userID == 0 {
		return []uint16{vip.GuestGroupID}, nil
	}

	mapped, err := s.store.MappedGroupIDs(ctx, userID)
	if err != nil {
		return nil, err
	}

	var vipEndAt *time.Time
	if HasPaidGroup(mapped) {
		vipEndAt, err = s.store.VipEndAt(ctx, userID)
		if err != nil {
			return nil, err
		}
	}

	return vip.EffectiveGroupIDs(userID, mapped, vipEndAt, now), nil
}

// ExpireVIP is the idempotent data-hygiene cleanup (v11
// `php think user:expire-vip` → UserExpireVipService::run). It deletes paid
// group mappings whose owning user's vip_end_at is nil or not after now and
// returns the deleted row count. Re-running after a successful pass deletes
// nothing (returns 0) and never errors — the effective-group determination is
// read-time and does not depend on this cleanup.
func (s *Service) ExpireVIP(ctx context.Context, now time.Time) (int64, error) {
	userIDs, err := s.store.PaidMappedUserIDs(ctx)
	if err != nil {
		return 0, err
	}
	if len(userIDs) == 0 {
		return 0, nil
	}

	// v11 UserExpireVipService::run selects the expired ids from the `user`
	// table (whereIn('id', $mappedUserIds)), so a paid mapping whose owning
	// `user` row is absent (an orphan row) is never deleted. Honor that when
	// the store can tell absence from a NULL vip_end_at; stores without the
	// capability keep the historical nil = expired behavior.
	candidates := userIDs
	if ue, ok := s.store.(UserExistence); ok {
		candidates = make([]uint32, 0, len(userIDs))
		for _, id := range userIDs {
			exists, err := ue.UserExists(ctx, id)
			if err != nil {
				return 0, err
			}
			if exists {
				candidates = append(candidates, id)
			}
		}
		if len(candidates) == 0 {
			return 0, nil
		}
	}

	// Pre-load each candidate's vip_end_at so the pure selection in vip can
	// stay error-free (vip.ExpiredUserIDs takes an error-free lookup).
	lookup := make(map[uint32]*time.Time, len(candidates))
	for _, id := range candidates {
		ve, err := s.store.VipEndAt(ctx, id)
		if err != nil {
			return 0, err
		}
		lookup[id] = ve
	}

	expired := vip.ExpiredUserIDs(candidates, func(id uint32) *time.Time {
		return lookup[id]
	}, now)
	if len(expired) == 0 {
		return 0, nil
	}
	return s.store.DeletePaidMappings(ctx, expired)
}
