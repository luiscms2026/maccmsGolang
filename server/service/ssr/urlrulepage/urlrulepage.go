// Package urlrulepage is the URLRULE01 entry point: a thin wrapper over the
// existing D05 url_rule service (server/service/ssr/urlrule). The v11
// UrlRuleDispatch miss handler parses the url_rule template, forwards to the
// content controller (Vod::show/Type::show/…), then resolves old links (301)
// or 404s. The url_rule parse/build is already implemented; the forward/301
// dispatch is the integrator's route wiring (no business logic of its own).
package urlrulepage

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// Service wraps the production url_rule service.
type Service struct {
	urls *urlrule.Service
}

// New returns a Service over the given urlrule.Service.
func New(u *urlrule.Service) *Service { return &Service{urls: u} }

// Parse reverses a path into a kind + params pair (v11 parseAny).
func (s *Service) Parse(ctx context.Context, path string) (urlrule.Resolved, error) {
	if s.urls == nil {
		return urlrule.Resolved{}, urlrule.ErrMiss
	}
	return s.urls.Parse(ctx, path)
}

// Build renders a content path for a kind + params (v11 build).
func (s *Service) Build(ctx context.Context, kind urlrule.Kind, params urlrule.Params) (string, error) {
	if s.urls == nil {
		return "", urlrule.ErrUnknownKind
	}
	return s.urls.Build(ctx, kind, params)
}

// ResolveAlias re-encodes a content alias under the kind's id_mode.
func (s *Service) ResolveAlias(kind urlrule.Kind, id int64, rawAlias string) (string, error) {
	if s.urls == nil {
		return "", urlrule.ErrUnknownKind
	}
	return s.urls.ResolveAlias(kind, id, rawAlias)
}
