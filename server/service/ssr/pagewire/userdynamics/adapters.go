package userdynamics

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/userdynamicspage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (userdynamicspage.Identity, error) {
		if token == "" {
			return userdynamicspage.Guest, nil
		}
		if service == nil {
			return userdynamicspage.Identity{}, errors.New("pagewire/userdynamics: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return userdynamicspage.Identity{}, err
		}
		if u == nil {
			return userdynamicspage.Guest, nil
		}
		return userdynamicspage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
