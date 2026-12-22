package art

import (
	"context"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"gorm.io/gorm"
)

// accessPolicy is the production artpage.AccessPolicy adapter over the member
// domain's real services (v11 UserAccessService::isAllowed + isPointsExempt +
// PopedomFilterService::hiddenTypeIds).
//
//   - AllowList  -> isAllowed(userId, typeId, 'list'), short-circuited to true
//     when the member system is off (v11 isAllowed's `user.status` gate);
//   - AllowRead  -> isAllowed(userId, typeId, 'play') (popedom column 3 is
//     "read" for articles);
//   - IsPointsExempt -> always false for now: the member/access Group shape
//     deliberately does not model user_group.points_exempt (see its package
//     doc). This is a documented gap (W07/D08); returning false is fail-closed
//     (never grants a points exemption).
//   - HiddenTypeIDs -> all `type` ids minus the union of the identity's
//     effective groups' type_rules (popedom_filter).
type accessPolicy struct {
	access              *access.Service
	groups              access.EffectiveGroupProvider
	defs                access.Definitions
	memberSystemEnabled bool
	popedomFilter       bool
	allTypeIDs          func(ctx context.Context) ([]int32, error)
	pointsExempt        func(ctx context.Context, groupIDs []uint16) (bool, error)
}

// NewAccessPolicy builds the production AccessPolicy. accessSvc/groupsSvc/defs
// come from pagewire/actor.NewAccessService; allTypeIDs from
// pagewire/actor.NewTypeIDSource; pointsExempt reads user_group.points_exempt
// (nil = never exempt, fail-closed).
func NewAccessPolicy(accessSvc *access.Service, groupsSvc access.EffectiveGroupProvider, defs access.Definitions, memberSystemEnabled, popedomFilter bool, allTypeIDs func(ctx context.Context) ([]int32, error), pointsExempt func(ctx context.Context, groupIDs []uint16) (bool, error)) artpage.AccessPolicy {
	return &accessPolicy{
		access:              accessSvc,
		groups:              groupsSvc,
		defs:                defs,
		memberSystemEnabled: memberSystemEnabled,
		popedomFilter:       popedomFilter,
		allTypeIDs:          allTypeIDs,
		pointsExempt:        pointsExempt,
	}
}

func (p *accessPolicy) AllowList(ctx context.Context, identity artpage.Identity, typeID int32) (bool, error) {
	if !p.memberSystemEnabled {
		return true, nil
	}
	if p.access == nil {
		return false, errNoAccessService
	}
	return p.access.IsAllowed(ctx, userIDOf(identity), int(typeID), access.ActionList)
}

func (p *accessPolicy) AllowRead(ctx context.Context, identity artpage.Identity, typeID int32) (bool, error) {
	if !p.memberSystemEnabled {
		return true, nil
	}
	if p.access == nil {
		return false, errNoAccessService
	}
	// v11 art read uses popedom column 3, which the member/access package names
	// ActionPlay (the column is shared: play for vod, read for art).
	return p.access.IsAllowed(ctx, userIDOf(identity), int(typeID), access.ActionPlay)
}

func (p *accessPolicy) IsPointsExempt(ctx context.Context, identity artpage.Identity) (bool, error) {
	// v11 UserAccessService::isPointsExempt returns true when the member system
	// is disabled (priced content is then open).
	if !p.memberSystemEnabled {
		return true, nil
	}
	if p.pointsExempt == nil || p.groups == nil {
		return false, nil
	}
	effIDs, err := p.groups.EffectiveGroupIDs(ctx, userIDOf(identity), time.Now())
	if err != nil {
		return false, err
	}
	if len(effIDs) == 0 {
		return false, nil
	}
	return p.pointsExempt(ctx, effIDs)
}

func (p *accessPolicy) HiddenTypeIDs(ctx context.Context, identity artpage.Identity) ([]int32, error) {
	if !p.popedomFilter {
		return nil, nil
	}
	if p.groups == nil || p.defs == nil || p.allTypeIDs == nil {
		return nil, errNoAccessService
	}
	effIDs, err := p.groups.EffectiveGroupIDs(ctx, userIDOf(identity), time.Now())
	if err != nil {
		return nil, err
	}
	defs, err := p.defs.Get(ctx, effIDs)
	if err != nil {
		return nil, err
	}
	all, visible := visibleTypeScope(defs)
	if all {
		return nil, nil
	}
	allIDs, err := p.allTypeIDs(ctx)
	if err != nil {
		return nil, err
	}
	hidden := make([]int32, 0, len(allIDs))
	for _, tid := range allIDs {
		if !visible[int(tid)] {
			hidden = append(hidden, tid)
		}
	}
	sort.Slice(hidden, func(i, j int) bool { return hidden[i] < hidden[j] })
	return hidden, nil
}

// visibleTypeScope reproduces v11 UserAccessService::visibleTypeScope.
func visibleTypeScope(defs map[uint16]access.Group) (all bool, visible map[int]bool) {
	visible = map[int]bool{}
	for _, g := range defs {
		if g.Status != 1 {
			continue
		}
		for _, k := range g.Rules {
			if k.Wildcard {
				return true, nil
			}
			visible[k.TypeID] = true
		}
	}
	return false, visible
}

func userIDOf(identity artpage.Identity) uint32 {
	if identity.UserID <= 0 {
		return 0
	}
	return uint32(identity.UserID)
}

// NewPointsExemptReader returns a reader that reports whether any of the given
// group ids is points-exempt (user_group.points_exempt = 1, v11
// UserAccessService::isPointsExempt).
func NewPointsExemptReader(db *gorm.DB) func(ctx context.Context, groupIDs []uint16) (bool, error) {
	return func(ctx context.Context, groupIDs []uint16) (bool, error) {
		if db == nil || len(groupIDs) == 0 {
			return false, nil
		}
		var count int64
		err := db.WithContext(ctx).Table("user_group").
			Where("id IN ? AND points_exempt = ?", groupIDs, 1).
			Count(&count).Error
		if err != nil {
			return false, err
		}
		return count > 0, nil
	}
}
