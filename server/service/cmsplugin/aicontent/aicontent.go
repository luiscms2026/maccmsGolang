// Package aicontent implements the D07 built-in plugin `aicontent`（AI 内容
// 生成）hook slice: the `vod.before_save` observation that queues a pending
// AI suggestion when a content update leaves one of the four draft fields
// empty. It mirrors v11 plugin/aicontent/AicontentPlugin.php (stage 18C).
//
// The plugin is a pure observer: on `vod.before_save` it decides, for each of
// the four descriptive field kinds — title (name), summary (blurb), tag
// (content_tag) and body (content) — whether the field is "missing" (empty in
// the current row and not filled by the incoming submit), and if so it calls
// the injected Enqueuer (v11 AiSuggestionService::enqueue, which internally
// forwards to AiJobService::enqueue) to register one pending ai_suggestion
// row. It never writes the generated content back into the payload, never
// publishes, and never runs the AI call itself: the result stays in
// ai_suggestion.status=pending until an administrator explicitly accepts it
// (v11 取舍 1). It is therefore guaranteed not to change the content being
// saved this round.
//
// Two independent switches gate the plugin:
//
//   - the dispatcher only calls Handle for enabled plugins (plugin.status=2),
//     the same gate as every hook listener;
//   - the plugin's own `plugin.aicontent.enabled` config (default false)
//     additionally gates auto-generation, so a site can keep the plugin
//     installed/enabled but temporarily pause the save-time queueing.
//
// Only updates are handled: a create carries no id (the content row has no rid
// yet, so a suggestion cannot anchor on it) and is a no-op. An enqueue error
// — most importantly the daily quota/budget rejection (ai_daily_quota_exceeded)
// — propagates out of Handle as a non-blocking hook error; the D07 dispatcher
// isolates it, so the save itself is never blocked (vod.before_save is not in
// BLOCKING_HOOK_POINTS).
//
// The package is self-contained: persistence and the AI queue are expressed
// through the injected Repository (vod descriptive fields + tag names),
// ConfigProvider (the plugin.aicontent scope) and Enqueuer (the suggestion
// enqueue), so the concrete GORM/content-taxonomy/suggestion adapters can be
// wired without touching this package. Tests run against an in-memory
// repository with synthetic values only; no database, network or real data is
// involved. The vod.before_save firing point in the vod save flow and the
// production GORM/tag-reader/suggestion wiring are separate concerns (待联调).
package aicontent

import (
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
)

// midVod is the content module id of the vod table (v11 MeiliMid::VOD), the
// only mid this plugin ever enqueues against.
const midVod = 1

// SupportedTypes returns the four draft field kinds the plugin auto-queues
// (v11 AicontentPlugin::SUPPORTED_TYPES): title, summary, tag and body. The
// set is a compile-time whitelist — even if the `types` config is polluted with
// other ai_suggestion type values (seo_title/seo_description/type_id), they are
// filtered out at use time and never auto-queued as a "missing field".
func SupportedTypes() []string {
	return []string{
		suggestion.TypeTitle,
		suggestion.TypeSummary,
		suggestion.TypeTag,
		suggestion.TypeBody,
	}
}

// isSupportedType reports whether typ is one of the four auto-queued kinds.
func isSupportedType(typ string) bool {
	switch typ {
	case suggestion.TypeTitle, suggestion.TypeSummary, suggestion.TypeTag, suggestion.TypeBody:
		return true
	default:
		return false
	}
}

// Config is the resolved `plugin.aicontent` scope for one request. Enabled and
// Types mirror AicontentPlugin::configFields(); Types is the requested set of
// missing-field kinds, filtered against SupportedTypes at use time.
type Config struct {
	// Enabled is plugin.aicontent.enabled. When false the Handle is a no-op —
	// the site can keep the plugin installed/enabled but pause auto-generation.
	Enabled bool
	// Types is plugin.aicontent.types (a string_list). Elements outside
	// SupportedTypes are ignored at use time.
	Types []string
}

// DefaultConfig returns the factory configuration: disabled, all four kinds.
func DefaultConfig() Config {
	return Config{Enabled: false, Types: SupportedTypes()}
}

// Vod is the descriptive-field view of a vod row the plugin reads before the
// save. Only the three single-column draft fields are exposed; tag lives in
// content_tag and is read through Repository.TagNames.
type Vod struct {
	Name    string // title, vod.name
	Blurb   string // summary, vod.blurb
	Content string // body, vod.content
}

// contentColumn maps a suggestion type to the vod column checked for
// emptiness. tag has no single column (it is applied via content_tag) and
// reports ok=false.
func contentColumn(typ string) (string, bool) {
	switch typ {
	case suggestion.TypeTitle:
		return "name", true
	case suggestion.TypeSummary:
		return "blurb", true
	case suggestion.TypeBody:
		return "content", true
	default:
		return "", false
	}
}

// columnValue returns the vod's current value for a content column returned by
// contentColumn. An unknown column yields "".
func (v Vod) columnValue(column string) string {
	switch column {
	case "name":
		return v.Name
	case "blurb":
		return v.Blurb
	case "content":
		return v.Content
	default:
		return ""
	}
}

// phpTrimChars is PHP trim()'s default character list, mirroring the v11
// `trim((string) $value)` emptiness check in AicontentPlugin::isFieldMissing.
const phpTrimChars = " \t\n\r\x00\x0B"

// phpTrim mirrors PHP trim()'s default charlist (not strings.TrimSpace, which
// trims a wider Unicode set). An emptiness decision that differs from v11 only
// on exotic whitespace would silently change which fields are auto-queued.
func phpTrim(s string) string {
	return strings.Trim(s, phpTrimChars)
}

// asString casts an incoming payload field to string, mirroring v11's
// `(string) $incoming[$column]`: a string passes through, anything else
// (including a missing/nil value, which callers never reach) yields "".
func asString(v any) string {
	s, _ := v.(string)
	return s
}
