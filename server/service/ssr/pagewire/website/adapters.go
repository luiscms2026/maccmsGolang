package website

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/websitepage"
)

// showGate is the production websitepage.ShowGate adapter (v11
// ContentListGateService::assertAccessible + VerifyChallengeService::check).
type showGate struct {
	captcha *captcha.Service
	enabled bool
	verify  bool
}

// NewShowGate builds the production ShowGate from the captcha service and the
// content_list config (see actorwire.LoadConfig).
func NewShowGate(service *captcha.Service, cfg actorwire.Config) websitepage.ShowGate {
	return &showGate{captcha: service, enabled: cfg.ContentListEnabled, verify: cfg.ContentListVerify}
}

func (g *showGate) CheckShow(ctx context.Context, token string) error {
	if !g.enabled {
		return websitepage.ErrContentListDisabled
	}
	if !g.verify {
		return nil
	}
	if g.captcha != nil && g.captcha.Check(ctx, captcha.TypeShow, token) {
		return nil
	}
	return websitepage.ErrVerificationRequired
}

// accessPolicy is the production websitepage.AccessPolicy adapter over
// member/access (v11 UserAccessService::isAllowed(userId, typeId, 'detail'),
// short-circuited to true when the member system is off).
type accessPolicy struct {
	access              *access.Service
	memberSystemEnabled bool
}

// NewAccessPolicy builds the production AccessPolicy. accessSvc comes from
// actorwire.NewAccessService.
func NewAccessPolicy(accessSvc *access.Service, memberSystemEnabled bool) websitepage.AccessPolicy {
	return &accessPolicy{access: accessSvc, memberSystemEnabled: memberSystemEnabled}
}

func (p *accessPolicy) AllowDetail(ctx context.Context, identity websitepage.Identity, typeID int32) (bool, error) {
	if !visibility.MemberEnabled(ctx, p.memberSystemEnabled) {
		return true, nil
	}
	if p.access == nil {
		return false, errNoAccessService
	}
	return p.access.IsAllowed(ctx, userIDOf(identity), int(typeID), access.ActionDetail)
}

func userIDOf(identity websitepage.Identity) uint32 {
	if identity.UserID <= 0 {
		return 0
	}
	return uint32(identity.UserID)
}

// NewIdentityResolver returns an IdentityResolver over the production member
// auth service (v11 ClientIdentity::resolve + findUserByToken).
func NewIdentityResolver(service *auth.Service) IdentityResolver {
	return func(ctx context.Context, token string) (websitepage.Identity, error) {
		if token == "" {
			return websitepage.Guest, nil
		}
		if service == nil {
			return websitepage.Identity{}, errNoAuthService
		}
		u, err := service.ResolveUser(ctx, token)
		if err != nil {
			return websitepage.Identity{}, err
		}
		if u == nil {
			return websitepage.Guest, nil
		}
		return websitepage.Identity{UserID: int64(u.ID), Authenticated: true}, nil
	}
}

var (
	errNoAuthService   = errors.New("pagewire/website: no member auth service wired")
	errNoAccessService = errors.New("pagewire/website: no member access service wired")
)
