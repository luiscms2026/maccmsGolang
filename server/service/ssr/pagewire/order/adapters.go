package order

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/orderpage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (orderpage.Identity, error) {
		if token == "" {
			return orderpage.Guest, nil
		}
		if service == nil {
			return orderpage.Identity{}, errors.New("pagewire/order: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return orderpage.Identity{}, err
		}
		if u == nil {
			return orderpage.Guest, nil
		}
		return orderpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
