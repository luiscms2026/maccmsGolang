package actor

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
)

// NewIdentityResolver returns an IdentityResolver over the production member
// auth service. A nil auth service fails closed: any non-empty token returns an
// error so a misconfigured wiring can never downgrade a signed-in member to a
// guest silently.
func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (actorpage.Identity, error) {
		if token == "" {
			return actorpage.Guest, nil
		}
		if service == nil {
			return actorpage.Identity{}, errNoAuthService
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return actorpage.Identity{}, err
		}
		if u == nil {
			return actorpage.Guest, nil
		}
		return actorpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}

var errNoAuthService = errors.New("pagewire/actor: no member auth service wired")
