// Package socialws implements the D07 built-in plugin `socialws`（实时社交推送）
// handle slice, mirroring v11 plugin/socialws/SocialWsPlugin.php (stage 18E).
//
// v11's socialws is a rewrite of the v10 addon of the same name: the v10 addon
// shipped its own WebSocket long-running process, which conflicts with v11's
// "stateless, single real-time channel" deployment. The v11 rewrite builds no
// WebSocket server, no long-running process and no second real-time channel —
// chatroom/private-message/notification events already flow through the single
// publisher entry (EventPublisher::publish) onto the SSE + Valkey Pub/Sub
// channel. This plugin only listens on the `sse.before_publish` hook point and
// does exactly two things there:
//
//  1. Event-type → throttle-domain mapping (ThrottleDomainFor). An SSE event
//     type says "what happened"; the throttle policy has to count "which class
//     of social push this belongs to" separately. Only the three social event
//     types are mapped (chat.message_created → socialws_chat, pm.received →
//     socialws_pm, notify.created → socialws_notify); any unmapped type (9A's
//     own diagnostic/degradation events, or future types this plugin has not
//     adopted yet) passes through untouched. This mapping is a pure function
//     with no I/O.
//  2. Throttle: for the mapped domain, count the event's channel
//     (room:vod:<id> for chat, user:<id> for pm/notify) in a fixed window and
//     drop the event when the count exceeds the threshold. `sse.before_publish`
//     is the one hook point of the seven whose caller consumes a drop (false)
//     return: a dropped event is not written to the replay window and is not
//     broadcast, but still consumes a monotonic id and does not roll back the
//     business-side write (see the v11 EventPublisher::publish contract).
//
// The counter uses the same fixed-window primitive as v11's shared
// SocialRateLimiter::incrementFixedWindow (INCR + first-increment EXPIRE), NOT
// its assert() — assert() throws when the threshold is hit, which the
// non-blocking dispatcher would isolate as "this plugin failed" and then pass
// the event through, the exact opposite of "drop on throttle hit".
// incrementFixedWindow only counts atomically and leaves the threshold
// comparison to the caller.
//
// The package is self-contained: the fixed-window counter is expressed through
// the Limiter interface and the per-domain thresholds/windows through the
// ConfigProvider interface, so the shared Valkey rate limiter and the
// plugin.socialws config scope can be wired in without touching this package.
// Tests run against an in-memory limiter with synthetic values only; no
// database, cache, network or real data is involved.
package socialws

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/sse"
)

// Throttle domains (the `<域>` segment of the rate-limiter key, distinct from
// the SSE channel name). The domain isolates the three classes of social push
// from each other so they never share a counter; the channel is what actually
// distinguishes "which chatroom" / "which user".
const (
	DomainChat   = "socialws_chat"
	DomainPM     = "socialws_pm"
	DomainNotify = "socialws_notify"
)

// ThrottleDomainFor maps an SSE event type to its throttle domain, mirroring
// v11 SocialWsPlugin::throttleDomainFor. It reports ok=false for any type
// outside the mapping table (9A's system.resync_required / system.diagnostic_tick
// events and any future type this plugin has not adopted) — the caller treats
// those as "not this plugin's throttle scope, pass through untouched". The
// lookup is a whitelist on purpose: mapping an unknown type to a default domain
// would fold events that must not be throttled into some domain's counter and
// wrongly drop them once it overruns.
func ThrottleDomainFor(eventType string) (domain string, ok bool) {
	switch eventType {
	case sse.EventTypeChatMessageCreated:
		return DomainChat, true
	case sse.EventTypePMReceived:
		return DomainPM, true
	case sse.EventTypeNotifyCreated:
		return DomainNotify, true
	default:
		return "", false
	}
}

// Config is the plugin.socialws config scope: six int fields, each
// (max, window) pair governing one throttle domain. A max or window value <= 0
// disables that domain's throttle (the same convention as v11
// SocialRateLimiter::assert's "configured to 0 means unlimited").
type Config struct {
	ChatMax      int
	ChatWindow   int
	PMMax        int
	PMWindow     int
	NotifyMax    int
	NotifyWindow int
}

// DefaultConfig returns the v11 configFields() defaults for plugin.socialws.
func DefaultConfig() Config {
	return Config{
		ChatMax:      30,
		ChatWindow:   10,
		PMMax:        20,
		PMWindow:     60,
		NotifyMax:    60,
		NotifyWindow: 60,
	}
}

// LimitsFor returns the (max, windowSeconds) pair for a throttle domain,
// mirroring v11 SocialWsPlugin::limitsFor. An unknown domain yields (0, 0),
// which disables throttling (max <= 0).
func (c Config) LimitsFor(domain string) (max, windowSeconds int) {
	switch domain {
	case DomainChat:
		return c.ChatMax, c.ChatWindow
	case DomainPM:
		return c.PMMax, c.PMWindow
	case DomainNotify:
		return c.NotifyMax, c.NotifyWindow
	default:
		return 0, 0
	}
}

// ConfigProvider supplies the plugin.socialws config scope at publish time.
// The concrete adapter reads the `plugin.socialws` scope from the existing
// config store (待联调); nil is interpreted as DefaultConfig.
type ConfigProvider interface {
	Config(ctx context.Context) (Config, error)
}

// ConfigFunc adapts a plain function to ConfigProvider.
type ConfigFunc func(ctx context.Context) (Config, error)

// Config implements ConfigProvider.
func (f ConfigFunc) Config(ctx context.Context) (Config, error) { return f(ctx) }

// Limiter is the fixed-window counter the plugin depends on, mirroring the one
// primitive v11 SocialRateLimiter exposes for quota-style counting
// (incrementFixedWindow): atomically increment the (domain, identity) counter
// and return the post-increment count. It does not compare against a threshold
// or throw — the caller (the plugin's Handle) owns that decision, so a
// threshold hit becomes a drop rather than an isolated plugin failure.
//
// The concrete adapter is the shared Valkey fixed-window rate limiter
// (待联调); MemoryLimiter backs tests and local development.
type Limiter interface {
	IncrementFixedWindow(ctx context.Context, domain, identity string, windowSeconds int) (int, error)
}
