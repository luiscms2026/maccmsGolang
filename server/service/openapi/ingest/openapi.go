package ingest

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
)

// AppResolver resolves the authenticated app's id and daily quota for the
// quota step. It runs only after the auth middleware has proven the signature,
// nonce, enabled status and the content:ingest scope, so it never leaks whether
// an app_key exists. The integrator wires it to the credential cache
// (credentials.Service.GetEffective) or a direct open_app query.
type AppResolver interface {
	// Resolve returns the app id and daily_quota for an already-authenticated
	// app_key. A lookup failure is returned unchanged.
	Resolve(ctx context.Context, appKey string) (appID uint64, dailyQuota int, err error)
}

// OpenAPIRequest carries the inputs for the /openapi/v1/ingest/:type variant.
// AuthRequest supplies the signature middleware with the raw HTTP-level inputs
// and its Body is also the ingest payload (so the HMAC signs over exactly the
// bytes that are then ingested). Key is the `?key=` site token, which the HMAC
// also signs over as part of AuthRequest.RawQuery.
type OpenAPIRequest struct {
	AuthRequest auth.Request
	Type        string
	Key         string
	ClientIP    string
}

// OpenAPI orchestrates the /openapi/v1/ingest/:type endpoint: the application-
// level HMAC + scope(content:ingest) + quota layered on top of the shared
// site-level Ingest (site `?key=` token + rate limit + items). It composes the
// already-delivered service/openapi/auth and service/openapi/quota slices; it
// re-implements no signing, nonce, quota or ingest rule.
type OpenAPI struct {
	core     *Service
	auth     *auth.OpenApiAuthMiddleware
	quota    *quota.Middleware
	resolver AppResolver
}

// NewOpenAPI returns an OpenAPI orchestrator. core, mw, q and resolver are all
// required; a nil value panics immediately (refuse startup) rather than failing
// on the first request — the same "no half-wired route" stance as quota.
func NewOpenAPI(core *Service, mw *auth.OpenApiAuthMiddleware, q *quota.Middleware, resolver AppResolver) *OpenAPI {
	if core == nil {
		panic("openapi/ingest: nil core service")
	}
	if mw == nil {
		panic("openapi/ingest: nil auth middleware")
	}
	if q == nil {
		panic("openapi/ingest: nil quota middleware")
	}
	if resolver == nil {
		panic("openapi/ingest: nil app resolver")
	}
	return &OpenAPI{core: core, auth: mw, quota: q, resolver: resolver}
}

// Ingest authenticates (HMAC → timestamp → nonce → enabled → scope
// content:ingest), resolves the app identity, asserts the app-level quota, then
// delegates to the shared site-level Ingest. The first failing step is returned
// unchanged: auth and quota rejections carry their own sentinels
// (auth.Code/quota.Code map them back to 401/403/429), while the shared Ingest
// rejections carry this package's sentinels (unauthenticated/not_found/
// too_many_requests/validation_failed).
func (o *OpenAPI) Ingest(ctx context.Context, req OpenAPIRequest) (*Response, error) {
	var resp *Response
	err := o.auth.Handle(ctx, req.AuthRequest, credentials.ScopeContentIngest, func(ctx context.Context) error {
		appID, dailyQuota, err := o.resolver.Resolve(ctx, req.AuthRequest.AppKey)
		if err != nil {
			return err
		}
		return o.quota.Handle(ctx, appID, dailyQuota, func(ctx context.Context) error {
			r, err := o.core.Ingest(ctx, Request{
				Type:     req.Type,
				Key:      req.Key,
				ClientIP: req.ClientIP,
				Body:     req.AuthRequest.Body,
			})
			resp = r
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}
