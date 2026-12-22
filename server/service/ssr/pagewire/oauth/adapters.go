package oauth

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/oauthpage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (oauthpage.Identity, error) {
		if token == "" {
			return oauthpage.Guest, nil
		}
		if service == nil {
			return oauthpage.Identity{}, errors.New("pagewire/oauth: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return oauthpage.Identity{}, err
		}
		if u == nil {
			return oauthpage.Guest, nil
		}
		return oauthpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
