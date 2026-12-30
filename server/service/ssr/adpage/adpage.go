// Package adpage is the AD01 entry point: a thin wrapper over the existing D06
// ad-click service (server/service/builder/adclick). The /ad/click endpoint is
// a 302 redirect (non-HTML) served directly by the integrator; this package
// only provides a typed wrapper so the AD01 surface has a single import point.
//
// Ad placement (theme ads / slot rendering) is D06 builder/templateads; the
// click is recorded as stat_event(ad_click) via the D15-ops writer (already in
// builder/adclick).
package adpage

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/adclick"
)

// Service wraps the production ad-click service.
type Service struct {
	click *adclick.Service
}

// New returns a Service over the given adclick.Service.
func New(c *adclick.Service) *Service { return &Service{click: c} }

// Handle resolves one GET /ad/click?t=<token> request to its 302 target
// (v11 builder/adclick.Handle). It returns "" for a reject (-> /).
func (s *Service) Handle(ctx context.Context, token, ip, ua string, sessionID, visitorID *string, userID int64) string {
	if s.click == nil {
		return ""
	}
	return s.click.Handle(ctx, token, ip, ua, sessionID, visitorID, userID)
}
