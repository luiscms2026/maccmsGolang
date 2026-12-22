package search

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/searchpage"
)

// searchGate is the production searchpage.SearchGate adapter (v11
// SearchService::assertEnabled + assertVerified): search.enabled switch +
// search.verify token requirement.
type searchGate struct {
	captcha *captcha.Service
	enabled bool
	verify  bool
}

func NewSearchGate(service *captcha.Service, enabled, verify bool) searchpage.SearchGate {
	return &searchGate{captcha: service, enabled: enabled, verify: verify}
}

func (g *searchGate) Check(ctx context.Context, verifyToken string) error {
	if !g.enabled {
		return searchpage.ErrSearchDisabled
	}
	if !g.verify {
		return nil
	}
	if g.captcha != nil && g.captcha.Check(ctx, captcha.TypeSearch, verifyToken) {
		return nil
	}
	return searchpage.ErrVerificationRequired
}
