package checkin

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/checkinpage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (checkinpage.Identity, error) {
		if token == "" {
			return checkinpage.Guest, nil
		}
		if service == nil {
			return checkinpage.Identity{}, errors.New("pagewire/checkin: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return checkinpage.Identity{}, err
		}
		if u == nil {
			return checkinpage.Guest, nil
		}
		return checkinpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
