package content

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
)

// AppIdentity is the quota-stage input, resolved after auth proves the app.
type AppIdentity struct {
	ID         uint64
	DailyQuota int
}

// AppResolver resolves the quota identity for an authenticated app_key. The
// integrator wires it to credentials.GetEffective (the quota middleware
// requires appID + daily_quota, which the auth middleware's Credential does not
// carry — v11 reads them via getEffective after the signature check). It runs
// only after the HMAC signature + scope checks have passed, so an unproven
// app_key never reaches this boundary.
type AppResolver interface {
	Resolve(ctx context.Context, appKey string) (AppIdentity, error)
}

// Endpoint wires the application-level auth → quota → dispatch chain for the
// content endpoints (v11 mounts OpenApiAuthMiddleware then
// OpenApiQuotaMiddleware before the Content controller). Auth runs first
// (HMAC signature + scope content:read); only after it passes does the quota
// gate run (rate limit first, then daily quota), and only after that does the
// dispatch read the content models. A failure at any stage short-circuits the
// rest, so a rejected request never reaches the read models.
type Endpoint struct {
	auth  *auth.OpenApiAuthMiddleware
	quota *quota.Middleware
	ctrl  *Controller
	app   AppResolver
}

// NewEndpoint returns an Endpoint. auth, quota, ctrl and app are all required
// (a nil value panics immediately — a half-wired endpoint must refuse to start
// rather than fail at request time, the same "refuse startup" stance as the
// quota middleware).
func NewEndpoint(a *auth.OpenApiAuthMiddleware, q *quota.Middleware, ctrl *Controller, app AppResolver) *Endpoint {
	if a == nil {
		panic("openapi/content: nil auth middleware")
	}
	if q == nil {
		panic("openapi/content: nil quota middleware (must be mounted after auth)")
	}
	if ctrl == nil {
		panic("openapi/content: nil controller")
	}
	if app == nil {
		panic("openapi/content: nil app resolver")
	}
	return &Endpoint{auth: a, quota: q, ctrl: ctrl, app: app}
}

// Index runs the auth → quota → dispatch pipeline for Content::index. typ is
// the router-extracted `:type` segment; req carries the signed request the auth
// middleware verifies (its Path is the full verbatim request path, still signed
// over even though typ is extracted from it by the router).
func (e *Endpoint) Index(ctx context.Context, req auth.Request, typ, lang, defaultLang string, query map[string]any) (ListResult, error) {
	var out ListResult
	err := e.auth.Handle(ctx, req, credentials.ScopeContentRead, func(ctx context.Context) error {
		app, err := e.app.Resolve(ctx, req.AppKey)
		if err != nil {
			return err
		}
		return e.quota.Handle(ctx, app.ID, app.DailyQuota, func(ctx context.Context) error {
			var err error
			out, err = e.ctrl.Index(ctx, typ, lang, defaultLang, query)
			return err
		})
	})
	return out, err
}

// Show runs the auth → quota → dispatch pipeline for Content::show. id is the
// router-extracted `:id` segment (v11 routes it as `\d+`).
func (e *Endpoint) Show(ctx context.Context, req auth.Request, typ string, id int64, lang, defaultLang, identity string) (DetailResult, error) {
	var out DetailResult
	err := e.auth.Handle(ctx, req, credentials.ScopeContentRead, func(ctx context.Context) error {
		app, err := e.app.Resolve(ctx, req.AppKey)
		if err != nil {
			return err
		}
		return e.quota.Handle(ctx, app.ID, app.DailyQuota, func(ctx context.Context) error {
			var err error
			out, err = e.ctrl.Show(ctx, typ, id, lang, defaultLang, identity)
			return err
		})
	})
	return out, err
}
