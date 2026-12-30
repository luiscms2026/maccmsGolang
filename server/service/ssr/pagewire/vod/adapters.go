package vod

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodpage"
)

// accessPolicy is the production vodpage.AccessPolicy adapter (v11
// UserAccessService::isAllowed list/detail/play + PopedomFilterService::
// hiddenTypeIds).
type accessPolicy struct {
	access              *access.Service
	memberSystemEnabled bool
	popedomFilter       bool
	groups              access.EffectiveGroupProvider
	defs                access.Definitions
	allTypeIDs          func(ctx context.Context) ([]int32, error)
}

func NewAccessPolicy(accessSvc *access.Service, groupsSvc access.EffectiveGroupProvider, defs access.Definitions, memberSystemEnabled, popedomFilter bool, allTypeIDs func(ctx context.Context) ([]int32, error)) vodpage.AccessPolicy {
	return &accessPolicy{access: accessSvc, groups: groupsSvc, defs: defs, memberSystemEnabled: memberSystemEnabled, popedomFilter: popedomFilter, allTypeIDs: allTypeIDs}
}

func (p *accessPolicy) allow(ctx context.Context, id vodpage.Identity, typeID int32, action string) (bool, error) {
	if !visibility.MemberEnabled(ctx, p.memberSystemEnabled) {
		return true, nil
	}
	if p.access == nil {
		return false, errors.New("pagewire/vod: no member access service wired")
	}
	uid := uint32(0)
	if id.UserID > 0 {
		uid = uint32(id.UserID)
	}
	return p.access.IsAllowed(ctx, uid, int(typeID), action)
}

func (p *accessPolicy) AllowList(ctx context.Context, id vodpage.Identity, typeID int32) (bool, error) {
	return p.allow(ctx, id, typeID, access.ActionList)
}
func (p *accessPolicy) AllowDetail(ctx context.Context, id vodpage.Identity, typeID int32) (bool, error) {
	return p.allow(ctx, id, typeID, access.ActionDetail)
}
func (p *accessPolicy) AllowPlay(ctx context.Context, id vodpage.Identity, typeID int32) (bool, error) {
	return p.allow(ctx, id, typeID, access.ActionPlay)
}

func (p *accessPolicy) HiddenTypeIDs(ctx context.Context, id vodpage.Identity) ([]int32, error) {
	if scope := visibility.From(ctx); scope != nil {
		return scope.Hidden, nil
	}
	if !p.popedomFilter {
		return nil, nil
	}
	if p.groups == nil || p.defs == nil || p.allTypeIDs == nil {
		return nil, errors.New("pagewire/vod: no member access service wired")
	}
	uid := uint32(0)
	if id.UserID > 0 {
		uid = uint32(id.UserID)
	}
	eff, err := p.groups.EffectiveGroupIDs(ctx, uid, time.Now())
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

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (vodpage.Identity, error) {
		if token == "" {
			return vodpage.Guest, nil
		}
		if service == nil {
			return vodpage.Identity{}, errors.New("pagewire/vod: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return vodpage.Identity{}, err
		}
		if u == nil {
			return vodpage.Guest, nil
		}
		return vodpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
