package cards

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cardspage"
)

func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (cardspage.Identity, error) {
		if token == "" {
			return cardspage.Guest, nil
		}
		if service == nil {
			return cardspage.Identity{}, errors.New("pagewire/cards: no member auth service wired")
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return cardspage.Identity{}, err
		}
		if u == nil {
			return cardspage.Guest, nil
		}
		return cardspage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}
