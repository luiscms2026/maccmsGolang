package usergroup

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/usergrouppage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (usergrouppage.Identity, error) {
		if token == "" {
			return usergrouppage.Guest, nil
		}
		if service == nil {
			return usergrouppage.Identity{}, errors.New("pagewire/usergroup: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return usergrouppage.Identity{}, err
		}
		if u == nil {
			return usergrouppage.Guest, nil
		}
		return usergrouppage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
