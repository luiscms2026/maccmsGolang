// Package alert implements the D15「告警规则与事件」slice of the ops domain:
// AlertRuleService (validation + CRUD), AlertEvaluateService (the
// pending→triggered→recovered state machine) and AlertEventService
// (acknowledge/list), over the v11 `alert_rule` / `alert_event` models.
// v11 references: app/common/service/alert/{AlertRuleService,AlertEvaluateService,
// AlertEventService,AlertDispatcher,AlertMetricSource}.php and
// app/common/command/AlertEvaluate.php (issue #747, reworked from v10
// application/common/util/AlertEngine.php).
//
//   - AlertRuleService validates every write against the v11 ALLOWED_KEYS /
//     REQUIRED_ON_CREATE whitelists, EXCLUDED_METRICS, the comparator /
//     aggregate / channel enums, the MAX_ABS_THRESHOLD / MAX_WINDOW_MINUTES
//     bounds and the "newly selected external channel must already have its
//     config.monitor credential" rule — any violation maps to 422
//     validation_failed.
//   - AlertEvaluateService drives the metric-rule state machine from the
//     MetricsService.SumRecentMinutes read contract: pending (continuously
//     satisfying for_minutes) → triggered (fire the event, then silence
//     re-notifies within silence_minutes) → recovered (not satisfying for
//     recover_minutes). A MetricsUnavailable read skips the round (never
//     "read zero"); one broken rule never affects the rest; EvaluateAll
//     returns a Stat and never an error (the command exits 0).
//
// Notification dispatch (channel drivers / storm guard) and the analytics
// anomaly detector are separate slices and left to the integrator; this
// package exposes a Notifier seam and a no-op default.
package alert

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// Sources (AlertEvaluateService::SOURCES).
const (
	SourceMetric    = "metric"
	SourceAnalytics = "analytics"
)

// Comparators (app/common/enum/AlertComparator).
const (
	ComparatorGt  = "gt"
	ComparatorGte = "gte"
	ComparatorLt  = "lt"
	ComparatorLte = "lte"
)

// Channels (app/common/enum/AlertChannel).
const (
	ChannelMail       = "mail"
	ChannelNotify     = "notify"
	ChannelWebhook    = "webhook"
	ChannelTelegram   = "telegram"
	ChannelDingtalk   = "dingtalk"
	ChannelWecom      = "wecom"
	ChannelServerchan = "serverchan"
)

// Event statuses (AlertEventService::STATUSES).
const (
	StatusTriggered    = "triggered"
	StatusRecovered    = "recovered"
	StatusAcknowledged = "acknowledged"
)

// Rule bounds (AlertRuleService constants).
const (
	// MaxWindowMinutes caps window_minutes (v11 MAX_WINDOW_MINUTES).
	MaxWindowMinutes = 1440
	// MaxMinutes caps for_minutes / silence_minutes / recover_minutes.
	MaxMinutes = 1440
	// MaxAbsThreshold caps |threshold| (v11 MAX_ABS_THRESHOLD).
	MaxAbsThreshold = 99_999_999_999_999
)

// SequenceBreakSec is v10 SEQUENCE_BREAK_SEC: a hit gap longer than this
// restarts the "continuously satisfying" timer (a cron that missed two hours
// must not fire a spurious alert the moment it resumes).
const SequenceBreakSec = 180

// DateTimeLayout mirrors v11 date('Y-m-d H:i:s').
const DateTimeLayout = "2006-01-02 15:04:05"

// Machine codes carried by this package's errors (v11 strings, so the HTTP
// adapter maps them 1:1 to 422/404 responses).
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned (possibly wrapped) so callers can use
// errors.Is; Code collapses them to the v11 machine codes.
var (
	// ErrValidationFailed is the base sentinel for every 422 rejection.
	ErrValidationFailed = errors.New("alert: validation_failed")
	// ErrNotFound is the 404 sentinel for a missing rule or event.
	ErrNotFound = errors.New("alert: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// wrapValidation returns err wrapping ErrValidationFailed.
func wrapValidation(msg string) error {
	return fmt.Errorf("alert: %s: %w", msg, ErrValidationFailed)
}

// AllowedKeys is the v11 AlertRuleService::ALLOWED_KEYS whitelist: any
// submitted key outside this list (or any key with a null value) is rejected.
var AllowedKeys = []string{
	"name", "enabled", "source", "metric", "tag", "aggregate", "window_minutes",
	"comparator", "threshold", "for_minutes", "severity", "silence_minutes",
	"recover_minutes", "channels", "channel_target", "detect_mode", "detect_param",
}

// RequiredOnCreate is the v11 REQUIRED_ON_CREATE set: these keys must be
// present (not necessarily non-empty) when creating a rule.
var RequiredOnCreate = []string{"name", "metric"}

// ExcludedMetrics are the v11 native metrics that may NOT be selected as an
// alert rule metric: plugin_hook_duration (duration-only), http_slow (curve
// only) and the six host/container gauges (instantaneous values don't fit
// count/sum). Exact v11 EXCLUDED_METRICS.
var ExcludedMetrics = []string{
	metrics.MetricPluginHookDuration,
	metrics.MetricHTTPSlow,
	metrics.MetricHostCPUPercent,
	metrics.MetricHostMemPercent,
	metrics.MetricHostDiskPercent,
	metrics.MetricMySQLThreadsRunning,
	metrics.MetricMySQLQPS,
	metrics.MetricValkeyUsedMemoryPercent,
}

// nativeAggregates are the only aggregates a v11 native metric may use.
var nativeAggregates = []string{"count", "sum"}

// v10Aggregates are the v10 metric-key aggregates (AlertMetricSource::V10_AGGREGATES).
var v10Aggregates = []string{"avg", "max", "min", "sum", "last", "p95"}

// comparatorValues is AlertComparator::values().
var comparatorValues = []string{ComparatorGt, ComparatorGte, ComparatorLt, ComparatorLte}

// channelValues is AlertChannel::values().
var channelValues = []string{
	ChannelMail, ChannelNotify, ChannelWebhook, ChannelTelegram,
	ChannelDingtalk, ChannelWecom, ChannelServerchan,
}

// analytics metric names + detect modes (AlertAnalyticsAnomaly); used only by
// the rule validator to keep the source=analytics validation faithful.
var (
	analyticsHourlyMetrics = []string{
		"analytics.pv", "analytics.uv", "analytics.session_cnt",
		"analytics.order_cnt", "analytics.order_amount",
	}
	analyticsDailyMetrics = []string{"analytics.bounce_rate", "analytics.recharge_amount"}
	analyticsDetectModes  = []string{"zscore", "zerodrop", "yoy", "mom"}
)

// nativeMetrics returns KNOWN_METRICS minus ExcludedMetrics (the v11 native
// metrics selectable as alert-rule metrics), in KNOWN_METRICS order.
func nativeMetrics() []string {
	excluded := make(map[string]struct{}, len(ExcludedMetrics))
	for _, m := range ExcludedMetrics {
		excluded[m] = struct{}{}
	}
	out := make([]string, 0, len(metrics.KNOWN_METRICS))
	for _, m := range metrics.KNOWN_METRICS {
		if _, ok := excluded[m]; !ok {
			out = append(out, m)
		}
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// isValidChannel reports whether ch is a registered channel name.
func isValidChannel(ch string) bool { return containsString(channelValues, ch) }

// channelUsesGlobalTarget reports whether ch reads its target/credentials from
// config.monitor (everything except mail), per AlertChannel::usesGlobalTarget.
func channelUsesGlobalTarget(ch string) bool { return ch != ChannelMail }

// channelRequiredConfigKeys returns the config.monitor keys a channel needs to
// be considered configured (AlertChannel::requiredConfigKeys). mail has none —
// its credentials live in config.mail.
func channelRequiredConfigKeys(ch string) []string {
	switch ch {
	case ChannelMail:
		return nil
	case ChannelNotify:
		return []string{"notify_user_ids"}
	case ChannelWebhook:
		return []string{"webhook_url"}
	case ChannelTelegram:
		return []string{"telegram_token", "telegram_chat_id"}
	case ChannelDingtalk:
		return []string{"dingtalk_token"}
	case ChannelWecom:
		return []string{"wecom_key"}
	case ChannelServerchan:
		return []string{"serverchan_key"}
	default:
		return nil
	}
}

// isSupportedAnalyticsMetric reports whether m is a source=analytics metric
// (AlertAnalyticsAnomaly::isSupported).
func isSupportedAnalyticsMetric(m string) bool {
	return containsString(analyticsHourlyMetrics, m) || containsString(analyticsDailyMetrics, m)
}

// comparatorSatisfied mirrors AlertComparator::satisfiedBy with the v10
// compare() default (gt) for any unrecognized comparator.
func comparatorSatisfied(op string, value, threshold float64) bool {
	switch op {
	case ComparatorGte:
		return value >= threshold
	case ComparatorLt:
		return value < threshold
	case ComparatorLte:
		return value <= threshold
	default:
		return value > threshold
	}
}

// ParseChannels splits a comma-joined channel list: lowercased, trimmed,
// deduped, only valid channels kept (AlertDispatcher::parseChannels).
func ParseChannels(raw string) []string {
	out := []string{}
	seen := map[string]struct{}{}
	for _, one := range strings.Split(raw, ",") {
		one = strings.ToLower(strings.TrimSpace(one))
		if one == "" || !isValidChannel(one) {
			continue
		}
		if _, ok := seen[one]; ok {
			continue
		}
		seen[one] = struct{}{}
		out = append(out, one)
	}
	return out
}

// joinChannels is implode(',', channels).
func joinChannels(ch []string) string { return strings.Join(ch, ",") }

// metricKey is the event metric snapshot: metric|tag when tagged, else metric.
func metricKey(metric, tag string) string {
	if tag != "" {
		return metric + "|" + tag
	}
	return metric
}

// formatDateTime is date('Y-m-d H:i:s', unix) in UTC.
func formatDateTime(unix int64) string {
	return time.Unix(unix, 0).Format(DateTimeLayout)
}

// formatMetricValue mirrors the v11 summary number formatting:
// number_format(v, 4) then rtrim '0' then rtrim '.'.
func formatMetricValue(v float64) string {
	s := fmt.Sprintf("%.4f", v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

// truncateRunes mirrors mb_substr(..., 0, n) — truncate to n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// hasDisallowedChar mirrors FormatCharGuard::hasDisallowedChar: rejects ASCII
// control chars (0x00-0x1F, 0x7F), U+2028/U+2029 and the Unicode Cf (format)
// category except U+200C/U+200D/U+00AD.
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if unicode.Is(unicode.Cf, r) && r != 0x200C && r != 0x200D && r != 0x00AD {
			return true
		}
	}
	return false
}

// isV10MetricKey mirrors the v10 metric-key charset `^[A-Za-z0-9_.\-|/]{1,64}$`.
func isV10MetricKey(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '_', c == '.', c == '-', c == '|', c == '/':
		default:
			return false
		}
	}
	return true
}
