package art

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
)

// IdentityResolver resolves the trusted member identity from the raw member
// token (v11 ClientIdentity::resolve + UserAuthService::findUserByToken).
// An empty/invalid token resolves to guest; only a token-store failure is an
// error.
type IdentityResolver func(ctx context.Context, memberToken string) (artpage.Identity, error)

// NewIdentityResolver returns an IdentityResolver over the production member
// auth service. A nil auth service fails closed on any non-empty token.
func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (artpage.Identity, error) {
		if token == "" {
			return artpage.Guest, nil
		}
		if service == nil {
			return artpage.Identity{}, errNoAuthService
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return artpage.Identity{}, err
		}
		if u == nil {
			return artpage.Guest, nil
		}
		return artpage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}

var (
	errNoAuthService   = errors.New("pagewire/art: no member auth service wired")
	errNoAccessService = errors.New("pagewire/art: no member access service wired")
)
