package notify

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/notifypage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (notifypage.Identity, error) {
		if token == "" {
			return notifypage.Guest, nil
		}
		if service == nil {
			return notifypage.Identity{}, errors.New("pagewire/notify: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return notifypage.Identity{}, err
		}
		if u == nil {
			return notifypage.Guest, nil
		}
		return notifypage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
