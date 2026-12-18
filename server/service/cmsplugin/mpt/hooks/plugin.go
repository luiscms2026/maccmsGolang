// Package hooks implements the D07 built-in plugin `mpt`'s hook listener — the
// Handle wiring the parent mpt package's rule dimension into the non-blocking
// hook dispatcher. It mirrors v11 plugin/mpt/MptPlugin.php and the hook
// contract in docs/contracts/plugin.md §4/§13.1.
//
// It owns exactly two behaviours and nothing else:
//
//  1. vod.detail_output (filter): when the vod hits an enabled pricing rule,
//     contribute `ext.mpt_required / mpt_unlocked / mpt_rule_id / mpt_points`
//     so the caller annotates the detail output with the matched rule, the
//     required points and the unlocked state. When the plugin is disabled, no
//     rule matches, the vod does not exist, or the payload carries no integer
//     vod id, nothing is contributed — pass through, no "mpt_required=false"
//     noise keys (v11 "没有命中任何规则时不贡献任何 ext 键").
//  2. order.after_pay (notify): observe the payment-success notification with
//     one audit log line and contribute nothing. The plugin never owns the
//     order transaction — it cannot block, debit or rewrite the order flow
//     (v11 "有意的最小实现": mpt unlocks spend the points balance directly via
//     MptRuleService::unlock and never pass through the order system).
//
// Any other hook point is a no-op. A resolver error is returned and isolated by
// the non-blocking dispatcher, so the detail annotation is simply dropped and
// the order notification proceeds. All facts come through the Resolver seam;
// tests run against synthetic doubles only — no database, network or real data.
package hooks

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	cmshooks "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
)

// The four ext keys the detail_output hook contributes (v11 §13.1).
const (
	KeyMptRequired = "mpt_required"
	KeyMptUnlocked = "mpt_unlocked"
	KeyMptRuleID   = "mpt_rule_id"
	KeyMptPoints   = "mpt_points"
)

// Plugin is the compiled-in mpt hook listener, implementing cmshooks.Plugin.
type Plugin struct {
	resolver Resolver
	logger   Logger
}

// NewPlugin returns a Plugin whose Handle resolves facts through resolver and
// records the order.after_pay observation through logger. A nil resolver is a
// no-op resolver (no rule ever matches); a nil logger records nothing. Both
// defaults are fail-safe: a missing dependency can never block the main flow.
func NewPlugin(resolver Resolver, logger Logger) *Plugin {
	if resolver == nil {
		resolver = noopResolver{}
	}
	return &Plugin{resolver: resolver, logger: logger}
}

// Slug implements cmshooks.Plugin.
func (p *Plugin) Slug() string { return "mpt" }

// Hooks implements cmshooks.Plugin. It listens on vod.detail_output and
// order.after_pay (v11 PluginRegistry::HOOK_VOD_DETAIL_OUTPUT /
// HOOK_ORDER_AFTER_PAY), matching lifecycle/registry.go's declaration.
func (p *Plugin) Hooks() []string {
	return []string{cmshooks.HookVodDetailOutput, cmshooks.HookOrderAfterPay}
}

// Handle implements cmshooks.Plugin. It is a no-op for any hook point outside
// the two it declares (未映射钩子原样放行). For order.after_pay it records the
// audit line and always returns a nil out map and drop=false — the order flow
// can never be blocked. For vod.detail_output it contributes the annotation map
// when a rule matches, and contributes nothing otherwise.
func (p *Plugin) Handle(ctx context.Context, hook string, payload map[string]any) (map[string]any, bool, error) {
	switch hook {
	case cmshooks.HookVodDetailOutput:
		return p.handleDetailOutput(ctx, payload)
	case cmshooks.HookOrderAfterPay:
		p.handleOrderAfterPay(payload)
		return nil, false, nil
	default:
		return nil, false, nil
	}
}

func (p *Plugin) handleDetailOutput(ctx context.Context, payload map[string]any) (map[string]any, bool, error) {
	vodID, ok := payloadVodID(payload)
	if !ok {
		return nil, false, nil
	}

	rule, err := p.resolver.ApplicableRule(ctx, vodID)
	if err != nil {
		return nil, false, err
	}
	if rule == nil {
		return nil, false, nil
	}

	userID := ParseUserID(identityString(payload["identity"]))
	unlocked, err := p.resolver.IsUnlocked(ctx, userID, rule.ScopeType, rule.ScopeID)
	if err != nil {
		return nil, false, err
	}

	existing := extMap(payload["ext"])
	return map[string]any{"ext": mergeExt(existing, annotation(rule, unlocked))}, false, nil
}

func (p *Plugin) handleOrderAfterPay(payload map[string]any) {
	if p.logger == nil {
		return
	}
	p.logger.Info(fmt.Sprintf(
		"mpt.order_after_pay observed: order_code=%s user_id=%s points=%s",
		asString(payload["order_code"]),
		asString(payload["user_id"]),
		asString(payload["points"]),
	))
}

// annotation builds the four ext keys from a matched rule and the unlock state.
func annotation(rule *mpt.Rule, unlocked bool) map[string]any {
	return map[string]any{
		KeyMptRequired: true,
		KeyMptUnlocked: unlocked,
		KeyMptRuleID:   rule.ID,
		KeyMptPoints:   rule.Points,
	}
}

// extMap returns the payload's ext value as a map, treating any non-map value
// as empty (v11 `is_array($payload['ext'] ?? null) ? $payload['ext'] : []`).
func extMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// mergeExt returns a new map containing every key of existing plus every key of
// add, mirroring the shallow-merge convention used by the other ext
// contributors (adminloginbg). It never mutates existing and never drops a key
// a previous listener already wrote.
func mergeExt(existing map[string]any, add map[string]any) map[string]any {
	out := make(map[string]any, len(existing)+len(add))
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range add {
		out[k] = v
	}
	return out
}

// payloadVodID extracts the integer vod id from the payload, mirroring v11
// `$payload['id'] ?? null` + `is_int($id)`. ok=false for a nil, non-integer or
// missing id. A JSON float (float64) is deliberately rejected, exactly like
// PHP's is_int.
func payloadVodID(payload map[string]any) (int64, bool) {
	raw, ok := payload["id"]
	if !ok || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case int:
		return int64(v), true
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case uint:
		return int64(v), true
	case uint8:
		return int64(v), true
	case uint16:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		return int64(v), true
	default:
		return 0, false
	}
}

// identityString returns the payload identity as a string, or "" when it is
// not a string (v11 `is_string($identity) ? $identity : ”`).
func identityString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// ParseUserID mirrors v11 ClientIdentity::parseUserId: an identity of the form
// "u:<id>" yields the integer user id; any other identity (a guest "ip:..." or
// empty) yields 0.
func ParseUserID(identity string) int64 {
	if !strings.HasPrefix(identity, "u:") {
		return 0
	}
	n, err := strconv.ParseInt(identity[2:], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// asString mirrors PHP's `(string)` cast for the order.after_pay audit line:
// nil → "", bool → "1"/"", numbers → decimal, floats without exponent, and
// anything else via fmt.Sprint.
func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "1"
		}
		return ""
	case int:
		return strconv.FormatInt(int64(t), 10)
	case int8:
		return strconv.FormatInt(int64(t), 10)
	case int16:
		return strconv.FormatInt(int64(t), 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint:
		return strconv.FormatUint(uint64(t), 10)
	case uint8:
		return strconv.FormatUint(uint64(t), 10)
	case uint16:
		return strconv.FormatUint(uint64(t), 10)
	case uint32:
		return strconv.FormatUint(uint64(t), 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float32:
		return strconv.FormatFloat(float64(t), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(t)
	}
}
