package actor

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"gorm.io/gorm"
)

// accessPolicy is the production actorpage.AccessPolicy adapter. It wires the
// two v11 decisions the actor detail page needs to the member domain's real
// services:
//
//   - AllowDetail -> UserAccessService::isAllowed(userId, typeId, 'detail'),
//     short-circuited to true when the member system is switched off
//     (v11 isAllowed's `user.status` gate);
//   - HiddenTypeIDs -> PopedomFilterService::hiddenTypeIds: all `type` ids
//     minus the union of the identity's effective groups' type_rules (an empty
//     result when the popedom_filter switch is off or a group holds `*`).
type accessPolicy struct {
	access              *access.Service
	groups              access.EffectiveGroupProvider
	defs                access.Definitions
	memberSystemEnabled bool
	popedomFilter       bool
	allTypeIDs          func(ctx context.Context) ([]int32, error)
}

// NewAccessPolicy builds the production AccessPolicy. accessSvc/groupsSvc/defs
// are the member domain's real services (see NewAccessService); allTypeIDs
// reads the `type` id column (v11 PopedomFilterService uses
// Db::name('type')->column('id'), no status/mid filter). A nil allTypeIDs only
// matters when popedom_filter is on — it fails closed with an error.
func NewAccessPolicy(accessSvc *access.Service, groupsSvc access.EffectiveGroupProvider, defs access.Definitions, cfg Config, allTypeIDs func(ctx context.Context) ([]int32, error)) actorpage.AccessPolicy {
	return &accessPolicy{
		access:              accessSvc,
		groups:              groupsSvc,
		defs:                defs,
		memberSystemEnabled: cfg.MemberSystemEnabled,
		popedomFilter:       cfg.PopedomFilter,
		allTypeIDs:          allTypeIDs,
	}
}

// AllowDetail implements actorpage.AccessPolicy. It fails closed when the
// access service is not wired (never a default allow).
func (p *accessPolicy) AllowDetail(ctx context.Context, identity actorpage.Identity, typeID int32) (bool, error) {
	if !p.memberSystemEnabled {
		return true, nil
	}
	if p.access == nil {
		return false, errNoAccessService
	}
	return p.access.IsAllowed(ctx, userIDOf(identity), int(typeID), access.ActionDetail)
}

// HiddenTypeIDs implements actorpage.AccessPolicy.
func (p *accessPolicy) HiddenTypeIDs(ctx context.Context, identity actorpage.Identity) ([]int32, error) {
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

// visibleTypeScope reproduces v11 UserAccessService::visibleTypeScope: the
// union of every status=1 effective group's type_rules. A wildcard in any
// group means "all visible" (all=true); otherwise visible carries the concrete
// type ids.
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

// userIDOf maps an actorpage.Identity user id to the uint32 the member access
// service expects. A negative id (impossible for a resolved identity) folds to
// guest (0), never a wrap.
func userIDOf(identity actorpage.Identity) uint32 {
	if identity.UserID <= 0 {
		return 0
	}
	return uint32(identity.UserID)
}

// NewAccessService wires the production member content-gate service over db:
// access.Definitions + groups.Service + access.Service. It is the single
// constructor the integrator uses to build the two sources the accessPolicy
// needs; the returned (accessSvc, groupsSvc, defs) are passed to
// NewAccessPolicy.
func NewAccessService(db *gorm.DB) (*access.Service, *groups.Service, access.Definitions) {
	defs := access.NewGormDefinitions(db)
	groupsSvc := groups.New(groups.NewGormStore(db))
	return access.New(defs, groupsSvc), groupsSvc, defs
}

// NewTypeIDSource returns the `type` id reader v11 PopedomFilterService uses
// (all rows, no status/mid filter, ascending).
func NewTypeIDSource(db *gorm.DB) func(ctx context.Context) ([]int32, error) {
	return func(ctx context.Context) ([]int32, error) {
		var raw []int64
		if err := db.WithContext(ctx).
			Raw(`SELECT id FROM type ORDER BY id ASC`).
			Scan(&raw).Error; err != nil {
			return nil, fmt.Errorf("pagewire/actor: read type ids: %w", err)
		}
		out := make([]int32, len(raw))
		for i, v := range raw {
			out[i] = int32(v)
		}
		return out, nil
	}
}

var errNoAccessService = errors.New("pagewire/actor: no member access service wired")
