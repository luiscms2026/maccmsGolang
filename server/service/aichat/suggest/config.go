package suggest

// Config is the resolved config snapshot the service reads for one request.
// It carries the ai_search scope (enabled/responses_enabled — the same gate as
// v11 AiResponsesService::enabled) and the search scope's suggest rate-limit
// keys (v11 AiSuggestService::consumeRate). The zero value is fail-closed for
// the enabled gate (disabled → 404) and unlimited for the rate limit; the
// factory defaults below are applied by the ConfigProvider, exactly like the
// suggestflow and chat slices.
type Config struct {
	// Enabled mirrors ai_search.enabled.
	Enabled bool
	// ResponsesEnabled mirrors ai_search.responses_enabled. The suggest
	// endpoint is on only when both are true.
	ResponsesEnabled bool
	// SuggestRateIP mirrors search.suggest_rate_ip (factory default
	// DefaultRateIP). Values <= 0 disable the limit (v11 `$limit <= 0`).
	SuggestRateIP int
	// SuggestRateWindowSec mirrors search.suggest_rate_window_sec (factory
	// default DefaultRateWindowSec), clamped to >= 1.
	SuggestRateWindowSec int
}

// Factory defaults of the search scope (v11 ConfigService::SEARCH_DEFAULTS),
// applied by the ConfigProvider.
const (
	// DefaultRateIP is search.suggest_rate_ip's factory default (90/window).
	DefaultRateIP = 90
	// DefaultRateWindowSec is search.suggest_rate_window_sec's factory default.
	DefaultRateWindowSec = 60
)

// ConfigProvider returns the resolved config for one request, read fresh per
// call. A nil provider yields the zero Config (disabled + unlimited).
type ConfigProvider func() Config

// normalizeConfig clamps the read-side bounds (v11 `max(1, …)` on the window).
// The rate-IP default is applied by the ConfigProvider, not here, so a stored 0
// keeps its "unlimited" meaning (v11 `?? 90` is a config-read concern).
func normalizeConfig(cfg Config) Config {
	if cfg.SuggestRateWindowSec < 1 {
		cfg.SuggestRateWindowSec = DefaultRateWindowSec
	}
	return cfg
}
