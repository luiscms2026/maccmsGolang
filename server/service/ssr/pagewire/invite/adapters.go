package invite

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/invitepage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (invitepage.Identity, error) {
		if token == "" {
			return invitepage.Guest, nil
		}
		if service == nil {
			return invitepage.Identity{}, errors.New("pagewire/invite: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return invitepage.Identity{}, err
		}
		if u == nil {
			return invitepage.Guest, nil
		}
		return invitepage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
