package plot

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/plotpage"
)

// accessPolicy is the production plotpage.AccessPolicy adapter (v11
// UserAccessService::isAllowed(userId, typeId, 'detail')).
type accessPolicy struct {
	access              *access.Service
	memberSystemEnabled bool
}

func NewAccessPolicy(accessSvc *access.Service, memberSystemEnabled bool) plotpage.AccessPolicy {
	return &accessPolicy{access: accessSvc, memberSystemEnabled: memberSystemEnabled}
}

func (p *accessPolicy) AllowDetail(ctx context.Context, id plotpage.Identity, typeID int32) (bool, error) {
	if !visibility.MemberEnabled(ctx, p.memberSystemEnabled) {
		return true, nil
	}
	if p.access == nil {
		return false, errors.New("pagewire/plot: no member access service wired")
	}
	uid := uint32(0)
	if id.UserID > 0 {
		uid = uint32(id.UserID)
	}
	return p.access.IsAllowed(ctx, uid, int(typeID), access.ActionDetail)
}

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (plotpage.Identity, error) {
		if token == "" {
			return plotpage.Guest, nil
		}
		if service == nil {
			return plotpage.Identity{}, errors.New("pagewire/plot: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return plotpage.Identity{}, err
		}
		if u == nil {
			return plotpage.Guest, nil
		}
		return plotpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
