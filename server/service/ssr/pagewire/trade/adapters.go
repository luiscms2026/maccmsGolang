package trade

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/tradepage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (tradepage.Identity, error) {
		if token == "" {
			return tradepage.Guest, nil
		}
		if service == nil {
			return tradepage.Identity{}, errors.New("pagewire/trade: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return tradepage.Identity{}, err
		}
		if u == nil {
			return tradepage.Guest, nil
		}
		return tradepage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
