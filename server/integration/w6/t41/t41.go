// Package t41 is the D08 「VIP 过期时点与组回退规则」 cross-package integration
// slice for the read-only member/vip module.
//
// member/vip is pure by design: its three read-time entry points —
// EffectiveGroupIDs, PrimaryGroupID and ExpiredUserIDs (all sharing the
// IsActive predicate) — take the `user_group_map` rows and the user's
// `vip_end_at` as injected inputs, because the wave-5 slice deliberately
// stopped at the persistence boundary (see its 待联调 note). This package owns
// that boundary: a synthetic in-memory fixture modelling exactly the two reads
// v11 performs in UserAccessService::effectiveGroupIds / ::primaryGroupId and
// UserExpireVipService::run, plus a Resolver that feeds those reads to the
// real vip functions.
//
// No rule is re-implemented here: every verdict comes from member/vip. The
// slice only proves that, when the same `user_group_map(user_id, group_id,
// sort)` and `user.vip_end_at` facts are read the way v11 reads them (the
// effective set as `column('group_id')` in stored order; the primary group as
// the smallest-`sort` row), the three entry points stay consistent. The sort
// column is the one fact the member/groups Store (w6/t14) does not model, so
// the primary-group label path is wired only here.
//
// The fixture is synthetic-only and process-local. vip_end_at is stored as a
// second-precision UTC instant (the value a production adapter would parse from
// v11's `Y-m-d H:i:s` datetime column); vip.IsActive then reproduces the PHP
// string comparison `vip_end_at > date('Y-m-d H:i:s')` byte-for-byte.
package t41

import (
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// DateTimeLayout is v11's second-precision SQL datetime layout, the exact
// format of user.vip_end_at (shared with service/trade/upgrade.DateTimeLayout).
const DateTimeLayout = "2006-01-02 15:04:05"

// Fixture models the two tables the vip rules read:
//
//   - user_group_map(user_id, group_id, sort) — the composite primary key
//     (user_id, group_id) makes duplicate group ids impossible and is the
//     stored order for the effective-set read;
//   - user(id, vip_end_at) — vip_end_at is NULL-able (absent here = NULL).
//
// It is not safe for concurrent use; tests drive it sequentially.
type Fixture struct {
	mappings map[uint32][]vip.Mapping
	vipEnd   map[uint32]time.Time
}

// NewFixture returns an empty fixture.
func NewFixture() *Fixture {
	return &Fixture{
		mappings: make(map[uint32][]vip.Mapping),
		vipEnd:   make(map[uint32]time.Time),
	}
}

// SetMappings records the user's user_group_map rows in stored order (the
// composite PK (user_id, group_id) order). A nil or empty slice clears the
// user's mappings.
func (f *Fixture) SetMappings(userID uint32, rows []vip.Mapping) {
	if len(rows) == 0 {
		delete(f.mappings, userID)
		return
	}
	cp := make([]vip.Mapping, len(rows))
	copy(cp, rows)
	f.mappings[userID] = cp
}

// SetVipEndAt records the user's vip_end_at. A zero time is recorded as
// "not set" (NULL), matching the NULL-able column.
func (f *Fixture) SetVipEndAt(userID uint32, vipEndAt time.Time) {
	if vipEndAt.IsZero() {
		delete(f.vipEnd, userID)
		return
	}
	f.vipEnd[userID] = vipEndAt
}

// groupIDs returns the user's group ids in stored order, ignoring sort — the
// shape of v11 `Db::name('user_group_map')->where('user_id', $uid)->column('group_id')`.
func (f *Fixture) groupIDs(userID uint32) []uint16 {
	rows := f.mappings[userID]
	if len(rows) == 0 {
		return nil
	}
	ids := make([]uint16, len(rows))
	for i, m := range rows {
		ids[i] = m.GroupID
	}
	return ids
}

// mappingRows returns the user's user_group_map rows (group_id + sort) in
// stored order, the shape consumed by vip.PrimaryGroupID.
func (f *Fixture) mappingRows(userID uint32) []vip.Mapping {
	rows := f.mappings[userID]
	if len(rows) == 0 {
		return nil
	}
	cp := make([]vip.Mapping, len(rows))
	copy(cp, rows)
	return cp
}

// vipEndAt returns the user's vip_end_at, or nil when the row is absent or the
// column is NULL. It is the error-free lookup vip.ExpiredUserIDs expects.
func (f *Fixture) vipEndAt(userID uint32) *time.Time {
	t, ok := f.vipEnd[userID]
	if !ok {
		return nil
	}
	cp := t
	return &cp
}

// paidMappedUserIDs returns the distinct user ids that hold at least one paid
// group mapping (group_id > vip.DefaultGroupID), sorted ascending for
// determinism — the shape of v11 UserExpireVipService::run step 1.
func (f *Fixture) paidMappedUserIDs() []uint32 {
	var out []uint32
	for userID, rows := range f.mappings {
		for _, m := range rows {
			if m.GroupID > vip.DefaultGroupID {
				out = append(out, userID)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Resolver wires the fixture reads to the three v11 read-time entry points.
// It performs no writes: ExpiredUserIDs only returns the selection a
// user:expire-vip runner would delete, leaving the deletion to the caller
// (member/vip is read-only).
type Resolver struct {
	fixture *Fixture
}

// NewResolver builds a Resolver over the given fixture.
func NewResolver(f *Fixture) *Resolver { return &Resolver{fixture: f} }

// EffectiveGroupIDs loads the user's mapped group ids and its vip_end_at, then
// delegates to vip.EffectiveGroupIDs (v11 UserAccessService::effectiveGroupIds).
func (r *Resolver) EffectiveGroupIDs(userID uint32, now time.Time) []uint16 {
	return vip.EffectiveGroupIDs(userID, r.fixture.groupIDs(userID), r.fixture.vipEndAt(userID), now)
}

// PrimaryGroupID loads the user's sort-carrying mappings and its vip_end_at,
// then delegates to vip.PrimaryGroupID (v11 UserAccessService::primaryGroupId,
// the main-group label on GET /api/auth/me).
func (r *Resolver) PrimaryGroupID(userID uint32, now time.Time) uint16 {
	return vip.PrimaryGroupID(userID, r.fixture.mappingRows(userID), r.fixture.vipEndAt(userID), now)
}

// ExpiredUserIDs returns the users whose paid-group mappings are stale — they
// hold a paid mapping and their vip_end_at is nil or not after now — the
// selection half of v11 `php think user:expire-vip`. It returns nil when no
// user is expired.
func (r *Resolver) ExpiredUserIDs(now time.Time) []uint32 {
	paid := r.fixture.paidMappedUserIDs()
	if len(paid) == 0 {
		return nil
	}
	return vip.ExpiredUserIDs(paid, r.fixture.vipEndAt, now)
}
