package alert

import (
	"context"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// ConfigSource is the narrow config access the rule validator needs. It is
// deliberately value-free: channel-credential checks only ever report whether a
// config.monitor key is configured (the v11 error names the missing key, never
// a value).
type ConfigSource interface {
	// MonitorHas reports whether config.monitor[key] is non-empty after trim.
	MonitorHas(key string) bool
	// MailRecipients returns the configured mail recipients (config.monitor.
	// alert_emails, then config.site.email fallback), already split/deduped.
	MailRecipients() []string
}

// noConfig is the zero ConfigSource: nothing configured, no mail recipients.
type noConfig struct{}

func (noConfig) MonitorHas(string) bool   { return false }
func (noConfig) MailRecipients() []string { return nil }

// AlertRuleService is the v11 AlertRuleService: rule CRUD with the
// buildAttributes validation (ALLOWED_KEYS / REQUIRED_ON_CREATE / metric +
// aggregate + comparator + channel enums + numeric bounds + channel-credential
// presence). The runtime-state columns are never written here — they belong to
// AlertEvaluateService.
type AlertRuleService struct {
	store  Store
	config ConfigSource
	now    func() time.Time
}

// NewRuleService returns an AlertRuleService backed by store. A nil config
// means "no credentials configured" (only relevant when a request explicitly
// selects a new global-target channel).
func NewRuleService(store Store, config ConfigSource) *AlertRuleService {
	if config == nil {
		config = noConfig{}
	}
	return &AlertRuleService{store: store, config: config, now: time.Now}
}

// List returns a page of rules (enabled first, then id asc) with the total.
func (s *AlertRuleService) List(ctx context.Context, page, perPage int) ([]AlertRule, int64, error) {
	return s.store.ListRules(ctx, page, perPage)
}

// Find returns the rule or ErrNotFound.
func (s *AlertRuleService) Find(ctx context.Context, id uint64) (*AlertRule, error) {
	return s.store.FindRule(ctx, id)
}

// Create validates data (v11 buildAttributes) and inserts the rule, returning
// the persisted row. data must be a JSON-object map where numbers are decoded
// with json.Decoder.UseNumber().
func (s *AlertRuleService) Create(ctx context.Context, data map[string]any) (*AlertRule, error) {
	rule, err := s.buildAttributes(data, nil)
	if err != nil {
		return nil, err
	}
	now := s.now().Format(DateTimeLayout)
	rule.CreatedAt = now
	rule.UpdatedAt = now
	id, err := s.store.CreateRule(ctx, rule)
	if err != nil {
		return nil, err
	}
	return s.store.FindRule(ctx, id)
}

// Update validates data against the existing row (unsubmitted keys keep their
// current values) and writes only the config columns.
func (s *AlertRuleService) Update(ctx context.Context, id uint64, data map[string]any) (*AlertRule, error) {
	existing, err := s.store.FindRule(ctx, id)
	if err != nil {
		return nil, err
	}
	rule, err := s.buildAttributes(data, existing)
	if err != nil {
		return nil, err
	}
	rule.ID = id
	rule.UpdatedAt = s.now().Format(DateTimeLayout)
	if err := s.store.UpdateRule(ctx, rule); err != nil {
		return nil, err
	}
	return s.store.FindRule(ctx, id)
}

// Delete removes the rule and its still-active events (v11 rule_del); ended
// history (with the rule-name snapshot) is kept.
func (s *AlertRuleService) Delete(ctx context.Context, id uint64) error {
	if _, err := s.store.FindRule(ctx, id); err != nil {
		return err
	}
	return s.store.DeleteRule(ctx, id)
}

// UpdateStatus enables (1) or disables (0) a rule.
func (s *AlertRuleService) UpdateStatus(ctx context.Context, id uint64, enabled int) (*AlertRule, error) {
	if _, err := s.store.FindRule(ctx, id); err != nil {
		return nil, err
	}
	if enabled != 0 && enabled != 1 {
		return nil, wrapValidation("enabled must be 0 or 1")
	}
	if err := s.store.UpdateRuleStatus(ctx, id, enabled); err != nil {
		return nil, err
	}
	return s.store.FindRule(ctx, id)
}

// EnableRecommended enables every disabled metric rule (analytics rules left
// untouched) and returns the number enabled (v11 rule_enable_recommended).
func (s *AlertRuleService) EnableRecommended(ctx context.Context) (int64, error) {
	return s.store.EnableRecommended(ctx)
}

// buildAttributes validates data and merges it with existing (nil on create)
// into a fully-populated AlertRule of config columns. It is the Go counterpart
// of v11 AlertRuleService::buildAttributes; any violation returns an error
// wrapping ErrValidationFailed (mapped to 422 by the HTTP adapter).
func (s *AlertRuleService) buildAttributes(data map[string]any, existing *AlertRule) (*AlertRule, error) {
	// 1. ALLOWED_KEYS: unknown key, or any key with a null value, → 422.
	for k, v := range data {
		if !containsString(AllowedKeys, k) || v == nil {
			return nil, wrapValidation("unknown key or null value: " + k)
		}
	}
	// 2. REQUIRED_ON_CREATE.
	if existing == nil {
		for _, k := range RequiredOnCreate {
			if _, ok := data[k]; !ok {
				return nil, wrapValidation("missing required field: " + k)
			}
		}
	}

	em := ruleToMap(existing)

	nameRaw, err := fieldText(data, em, "name", "")
	if err != nil {
		return nil, err
	}
	name, err := assertText(nameRaw, 100)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, wrapValidation("name is required")
	}

	source, err := fieldText(data, em, "source", SourceMetric)
	if err != nil {
		return nil, err
	}
	if source != SourceMetric && source != SourceAnalytics {
		return nil, wrapValidation("invalid source")
	}

	metric, err := fieldText(data, em, "metric", "")
	if err != nil {
		return nil, err
	}
	tagRaw, err := fieldText(data, em, "tag", "")
	if err != nil {
		return nil, err
	}
	tag, err := assertText(tagRaw, 191)
	if err != nil {
		return nil, err
	}
	if strings.Contains(metric, "|") {
		if _, tagProvided := data["tag"]; tagProvided && tag != "" {
			return nil, wrapValidation("metric already carries a tag")
		}
		parts := strings.SplitN(metric, "|", 2)
		metric, tag = parts[0], parts[1]
	}

	aggregateDefault := "avg"
	if source == SourceMetric && containsString(nativeMetrics(), metric) {
		aggregateDefault = "count"
	}
	aggregate, err := fieldText(data, em, "aggregate", aggregateDefault)
	if err != nil {
		return nil, err
	}

	if source == SourceAnalytics {
		if !isSupportedAnalyticsMetric(metric) {
			return nil, wrapValidation("unsupported analytics metric")
		}
		aggregate = "last"
	} else if containsString(nativeMetrics(), metric) {
		if !containsString(nativeAggregates, aggregate) ||
			containsString(metrics.DURATION_METRICS, metric) != (aggregate == "sum") {
			return nil, wrapValidation("invalid aggregate for metric")
		}
	} else {
		v10Key := metric
		if tag != "" {
			v10Key = metric + "|" + tag
		}
		if containsString(ExcludedMetrics, metric) || !isV10MetricKey(v10Key) || !containsString(v10Aggregates, aggregate) {
			return nil, wrapValidation("invalid metric or aggregate")
		}
	}

	comparator, err := fieldText(data, em, "comparator", ComparatorGt)
	if err != nil {
		return nil, err
	}
	if !containsString(comparatorValues, comparator) {
		return nil, wrapValidation("invalid comparator")
	}

	threshold, err := parseThreshold(fieldRaw(data, em, "threshold", 0))
	if err != nil {
		return nil, err
	}

	windowMinutes, err := assertRangeUint(fieldRaw(data, em, "window_minutes", 5), 1, MaxWindowMinutes)
	if err != nil {
		return nil, err
	}
	forMinutes, err := assertRangeUint(fieldRaw(data, em, "for_minutes", 3), 0, MaxMinutes)
	if err != nil {
		return nil, err
	}
	severity, err := assertRangeUint(fieldRaw(data, em, "severity", 2), 1, 3)
	if err != nil {
		return nil, err
	}
	silenceMinutes, err := assertRangeUint(fieldRaw(data, em, "silence_minutes", 30), 0, MaxMinutes)
	if err != nil {
		return nil, err
	}
	recoverMinutes, err := assertRangeUint(fieldRaw(data, em, "recover_minutes", 3), 0, MaxMinutes)
	if err != nil {
		return nil, err
	}

	channels, err := assertChannels(data, em)
	if err != nil {
		return nil, err
	}
	channelTargetRaw, err := fieldText(data, em, "channel_target", "")
	if err != nil {
		return nil, err
	}
	channelTarget, err := assertText(channelTargetRaw, 255)
	if err != nil {
		return nil, err
	}

	if containsString(channels, ChannelMail) {
		mailChanged := false
		if _, ok := data["channel_target"]; ok {
			mailChanged = true
		} else if existing == nil || !containsString(ParseChannels(existing.Channels), ChannelMail) {
			mailChanged = true
		}
		if channelTarget == "" {
			if mailChanged && len(s.config.MailRecipients()) == 0 {
				return nil, wrapValidation("mail recipient missing")
			}
		} else if !isValidEmail(channelTarget) {
			return nil, wrapValidation("channel_target must be an email")
		}
	} else if channelTarget != "" {
		return nil, wrapValidation("channel_target must be empty for non-mail channels")
	}

	// Newly selected global-target channels must already have credentials
	// configured (v11 issue #56); untouched channels are not re-checked.
	previous := []string{}
	if existing != nil {
		previous = ParseChannels(existing.Channels)
	}
	if _, channelsProvided := data["channels"]; channelsProvided {
		for _, ch := range channels {
			if !containsString(previous, ch) && channelUsesGlobalTarget(ch) {
				if err := s.assertChannelConfigured(ch); err != nil {
					return nil, err
				}
			}
		}
	}

	detectMode := "threshold"
	detectParam := ""
	if source == SourceAnalytics {
		forMinutes = 0
		dm, err := fieldText(data, em, "detect_mode", "zscore")
		if err != nil {
			return nil, err
		}
		detectMode = strings.TrimSpace(dm)
		if !containsString(analyticsDetectModes, detectMode) {
			return nil, wrapValidation("invalid detect_mode")
		}
		dp, err := fieldText(data, em, "detect_param", "")
		if err != nil {
			return nil, err
		}
		detectParam = strings.TrimSpace(dp)
		if detectParam != "" && (utf8.RuneCountInString(detectParam) > 500 || !isJSONArrayOrObject(detectParam)) {
			return nil, wrapValidation("invalid detect_param")
		}
	}

	enabled, err := assertEnumInt(fieldRaw(data, em, "enabled", 1), 0, 1)
	if err != nil {
		return nil, err
	}

	return &AlertRule{
		Name:           name,
		Enabled:        enabled,
		Source:         source,
		Metric:         metric,
		Tag:            tag,
		Aggregate:      aggregate,
		WindowMinutes:  windowMinutes,
		Comparator:     comparator,
		Threshold:      threshold,
		ForMinutes:     forMinutes,
		Severity:       severity,
		SilenceMinutes: silenceMinutes,
		RecoverMinutes: recoverMinutes,
		Channels:       joinChannels(channels),
		ChannelTarget:  channelTarget,
		DetectMode:     detectMode,
		DetectParam:    detectParam,
	}, nil
}

func (s *AlertRuleService) assertChannelConfigured(ch string) error {
	for _, key := range channelRequiredConfigKeys(ch) {
		if !s.config.MonitorHas(key) {
			return wrapValidation("channel " + ch + " missing config key " + key)
		}
	}
	return nil
}

// ruleToMap flattens the config columns of an existing rule into the
// map[string]any shape the v11 $existing array has.
func ruleToMap(r *AlertRule) map[string]any {
	if r == nil {
		return nil
	}
	return map[string]any{
		"name":            r.Name,
		"enabled":         r.Enabled,
		"source":          r.Source,
		"metric":          r.Metric,
		"tag":             r.Tag,
		"aggregate":       r.Aggregate,
		"window_minutes":  r.WindowMinutes,
		"comparator":      r.Comparator,
		"threshold":       r.Threshold,
		"for_minutes":     r.ForMinutes,
		"severity":        r.Severity,
		"silence_minutes": r.SilenceMinutes,
		"recover_minutes": r.RecoverMinutes,
		"channels":        r.Channels,
		"channel_target":  r.ChannelTarget,
		"detect_mode":     r.DetectMode,
		"detect_param":    r.DetectParam,
	}
}

// fieldRaw mirrors v11 fieldRaw: submitted value, else existing, else default.
func fieldRaw(data, existingMap map[string]any, key string, def any) any {
	if v, ok := data[key]; ok {
		return v
	}
	if existingMap != nil {
		if v, ok := existingMap[key]; ok {
			return v
		}
	}
	return def
}

// fieldText mirrors v11 AlertRuleService::field for string fields: a submitted
// value must be a JSON string (the existing/default fallback is already a
// string). null is rejected earlier by the AllowedKeys scan.
func fieldText(data, existingMap map[string]any, key string, def string) (string, error) {
	v := fieldRaw(data, existingMap, key, def)
	s, ok := v.(string)
	if !ok {
		return "", wrapValidation("field " + key + " must be a string")
	}
	return s, nil
}

// assertChannels mirrors v11 assertChannels: absent → existing channels (or the
// notify default on create); present → a JSON list of valid channel names,
// deduped.
func assertChannels(data, existingMap map[string]any) ([]string, error) {
	raw, ok := data["channels"]
	if !ok {
		if existingMap != nil {
			if s, ok := existingMap["channels"].(string); ok {
				return ParseChannels(s), nil
			}
			return []string{}, nil
		}
		return []string{ChannelNotify}, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, wrapValidation("channels must be an array")
	}
	out := []string{}
	seen := map[string]struct{}{}
	for _, item := range arr {
		ch, ok := item.(string)
		if !ok || !isValidChannel(ch) {
			return nil, wrapValidation("invalid channel")
		}
		if _, dup := seen[ch]; dup {
			continue
		}
		seen[ch] = struct{}{}
		out = append(out, ch)
	}
	return out, nil
}

// assertRangeUint mirrors v11 assertRangeUint (strictUint + bounds).
func assertRangeUint(v any, min, max int) (int, error) {
	n, ok := strictUint(v)
	if !ok || n < min || n > max {
		return 0, wrapValidation("field out of range")
	}
	return n, nil
}

// assertEnumInt mirrors v11 assertEnumInt (strictUint + whitelist).
func assertEnumInt(v any, allowed ...int) (int, error) {
	n, ok := strictUint(v)
	if !ok {
		return 0, wrapValidation("field must be a non-negative integer")
	}
	for _, a := range allowed {
		if n == a {
			return n, nil
		}
	}
	return 0, wrapValidation("field value not allowed")
}

// isValidEmail reports whether s is a bare, valid email address (the Go
// equivalent of filter_var($s, FILTER_VALIDATE_EMAIL) for channel_target).
func isValidEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s {
		return false
	}
	return strings.Contains(a.Address, "@")
}
