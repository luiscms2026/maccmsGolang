package socialws

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
)

// ErrLimiterNotWired is returned by Handle when the plugin is constructed with
// a nil Limiter. The non-blocking dispatcher isolates the error and passes the
// event through, so a missing limiter never drops real traffic.
var ErrLimiterNotWired = errors.New("socialws: limiter not wired")

// Plugin is the compiled-in socialws hook listener, implementing hooks.Plugin.
// It listens only on sse.before_publish and returns drop=true when a mapped
// event type's channel overruns its domain threshold inside the fixed window.
type Plugin struct {
	cfg     ConfigProvider
	limiter Limiter
}

// NewPlugin returns a Plugin reading config through cfg and counting through
// limiter. A nil cfg yields DefaultConfig; a nil limiter makes Handle return
// ErrLimiterNotWired (isolated by the dispatcher → event passes through).
func NewPlugin(limiter Limiter, cfg ConfigProvider) *Plugin {
	if cfg == nil {
		cfg = ConfigFunc(func(context.Context) (Config, error) { return DefaultConfig(), nil })
	}
	return &Plugin{cfg: cfg, limiter: limiter}
}

// Slug implements hooks.Plugin.
func (p *Plugin) Slug() string { return "socialws" }

// Hooks implements hooks.Plugin. It listens only on sse.before_publish
// (v11 PluginRegistry::HOOK_SSE_BEFORE_PUBLISH).
func (p *Plugin) Hooks() []string { return []string{hooks.HookSseBeforePublish} }

// Handle implements hooks.Plugin. For sse.before_publish it extracts the event
// type and channel from the payload, maps the type to a throttle domain, reads
// that domain's (max, window) from config and counts the channel's fixed-window
// hits; it returns drop=true when the count exceeds max. Any other hook point,
// an unmapped event type, an empty channel, or a max/window value <= 0 all
// contribute nothing and drop nothing (pass through). The returned out map is
// always nil — socialws never rewrites the event body, it only drops or passes.
//
// A limiter error (e.g. Valkey unavailable) is returned and isolated by the
// non-blocking dispatcher, which then passes the event through — mirroring
// v11's socialws calling incrementFixedWindow (not assert), whose Redis
// exception is caught by HookDispatcher as "this plugin failed" and logged
// rather than dropping the event.
func (p *Plugin) Handle(ctx context.Context, hook string, payload map[string]any) (map[string]any, bool, error) {
	if hook != hooks.HookSseBeforePublish {
		return nil, false, nil
	}

	eventType, _ := payload["event_type"].(string)
	channel, _ := payload["channel"].(string)

	domain, ok := ThrottleDomainFor(eventType)
	if !ok || channel == "" {
		return nil, false, nil
	}

	cfg, err := p.cfg.Config(ctx)
	if err != nil {
		return nil, false, err
	}
	max, windowSeconds := cfg.LimitsFor(domain)
	if max <= 0 || windowSeconds <= 0 {
		// Threshold or window configured to 0 disables this domain's throttle
		// (v11 SocialRateLimiter::assert convention), no count comparison.
		return nil, false, nil
	}

	if p.limiter == nil {
		return nil, false, ErrLimiterNotWired
	}
	count, err := p.limiter.IncrementFixedWindow(ctx, domain, channel, windowSeconds)
	if err != nil {
		return nil, false, err
	}

	return nil, count > max, nil
}
