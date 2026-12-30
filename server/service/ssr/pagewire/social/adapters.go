package social

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/socialpage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (socialpage.Identity, error) {
		if token == "" {
			return socialpage.Guest, nil
		}
		if service == nil {
			return socialpage.Identity{}, errors.New("pagewire/social: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return socialpage.Identity{}, err
		}
		if u == nil {
			return socialpage.Guest, nil
		}
		return socialpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
