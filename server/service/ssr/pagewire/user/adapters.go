package user

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/userpage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (userpage.Identity, error) {
		if token == "" {
			return userpage.Guest, nil
		}
		if service == nil {
			return userpage.Identity{}, errors.New("pagewire/user: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return userpage.Identity{}, err
		}
		if u == nil {
			return userpage.Guest, nil
		}
		return userpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
