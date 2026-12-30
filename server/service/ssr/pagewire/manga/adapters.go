package manga

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
)

// accessPolicy is the production mangapage.AccessPolicy adapter (v11
// UserAccessService::isAllowed list/detail + isPointsExempt +
// PopedomFilterService::hiddenTypeIds). IsPointsExempt is not modeled in
// member/access (fail-closed false).
type accessPolicy struct {
	access              *access.Service
	groups              access.EffectiveGroupProvider
	defs                access.Definitions
	memberSystemEnabled bool
	popedomFilter       bool
	allTypeIDs          func(ctx context.Context) ([]int32, error)
}

func NewAccessPolicy(accessSvc *access.Service, groupsSvc access.EffectiveGroupProvider, defs access.Definitions, memberSystemEnabled, popedomFilter bool, allTypeIDs func(ctx context.Context) ([]int32, error)) mangapage.AccessPolicy {
	return &accessPolicy{access: accessSvc, groups: groupsSvc, defs: defs, memberSystemEnabled: memberSystemEnabled, popedomFilter: popedomFilter, allTypeIDs: allTypeIDs}
}

func (p *accessPolicy) AllowList(ctx context.Context, id mangapage.Identity, typeID int32) (bool, error) {
	if !visibility.MemberEnabled(ctx, p.memberSystemEnabled) {
		return true, nil
	}
	if p.access == nil {
		return false, errNoAccess
	}
	return p.access.IsAllowed(ctx, userIDOf(id), int(typeID), access.ActionList)
}

func (p *accessPolicy) AllowRead(ctx context.Context, id mangapage.Identity, typeID int32) (bool, error) {
	if !visibility.MemberEnabled(ctx, p.memberSystemEnabled) {
		return true, nil
	}
	if p.access == nil {
		return false, errNoAccess
	}
	return p.access.IsAllowed(ctx, userIDOf(id), int(typeID), access.ActionDetail)
}

func (p *accessPolicy) IsPointsExempt(context.Context, mangapage.Identity) (bool, error) {
	return false, nil
}

func (p *accessPolicy) HiddenTypeIDs(ctx context.Context, id mangapage.Identity) ([]int32, error) {
	if scope := visibility.From(ctx); scope != nil {
		return scope.Hidden, nil
	}
	if !p.popedomFilter {
		return nil, nil
	}
	if p.groups == nil || p.defs == nil || p.allTypeIDs == nil {
		return nil, errNoAccess
	}
	eff, err := p.groups.EffectiveGroupIDs(ctx, userIDOf(id), time.Now())
	if err != nil {
		return nil, err
	}
	defs, err := p.defs.Get(ctx, eff)
	if err != nil {
		return nil, err
	}
	all, visible := visibleScope(defs)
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

func visibleScope(defs map[uint16]access.Group) (bool, map[int]bool) {
	visible := map[int]bool{}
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

func userIDOf(id mangapage.Identity) uint32 {
	if id.UserID <= 0 {
		return 0
	}
	return uint32(id.UserID)
}

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (mangapage.Identity, error) {
		if token == "" {
			return mangapage.Guest, nil
		}
		if service == nil {
			return mangapage.Identity{}, errNoAuth
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return mangapage.Identity{}, err
		}
		if u == nil {
			return mangapage.Guest, nil
		}
		return mangapage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}

var (
	errNoAuth   = errors.New("pagewire/manga: no member auth service wired")
	errNoAccess = errors.New("pagewire/manga: no member access service wired")
)
