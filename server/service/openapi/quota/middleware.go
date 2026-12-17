package quota

import (
	"context"
)

// Middleware is the D17 quota + rate-limit middleware (v11
// OpenApiQuotaMiddleware). It MUST be mounted after OpenApiAuthMiddleware, and
// that ordering is enforced structurally rather than at request time:
//
//   - Handle takes the already-authenticated app identity (appID, dailyQuota)
//     as explicit inputs — never the raw appKey. There is therefore no
//     appKey → appID re-resolution path inside this middleware that could
//     silently succeed when the middleware is accidentally mounted before auth
//     (the failure the v11 RuntimeException and 17-open.md §H「拒绝启动而非
//     运行时抛异常」guard against). To call Handle at all, the integrator must
//     already hold an appID, which only the preceding auth middleware's
//     credential resolution can produce.
//   - NewMiddleware refuses to start (panics) when the quota service is nil, so
//     a half-wired route fails at startup during assembly rather than on the
//     first request.
//
// It does not re-verify the signature, mirroring v11's decision to not mutate
// the auth middleware's fixed-order contract. The integrator resolves
// appID/dailyQuota from the auth middleware's proven identity (auth Store +
// credentials.GetEffective) in the HTTP adapter and passes them here; the
// rate-limit parameters (rateMax, windowSec) come from config.open_app
// (rate_limit_max / rate_limit_window_seconds).
type Middleware struct {
	quota     *OpenApiQuotaService
	rateMax   int
	windowSec int
}

// NewMiddleware returns a Middleware wiring the quota service and the
// rate-limit config. quota is required and a nil value panics immediately
// (refuse startup) — a route cannot be assembled with a quota middleware that
// has no service behind it.
func NewMiddleware(quota *OpenApiQuotaService, rateMax, windowSec int) *Middleware {
	if quota == nil {
		panic("openapi/quota: nil quota service (quota middleware must be wired with a service, mounted after auth)")
	}
	return &Middleware{quota: quota, rateMax: rateMax, windowSec: windowSec}
}

// Handle asserts the rate-limit + quota limits for the already-authenticated
// app, then invokes next only when the request is within limits. next may be
// nil (the middleware then acts as a pure guard). Infrastructure errors (quota
// Store failure) propagate unchanged; rate-limit and quota rejections carry
// ErrRateLimited / ErrQuotaExceeded.
func (m *Middleware) Handle(ctx context.Context, appID uint64, dailyQuota int, next func(context.Context) error) error {
	if err := m.quota.AssertWithinLimits(ctx, appID, dailyQuota, m.rateMax, m.windowSec); err != nil {
		return err
	}
	if next == nil {
		return nil
	}
	return next(ctx)
}
