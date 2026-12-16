// Package configfields implements the compile-time registry of the seven
// built-in plugins' configFields() declarations as a production
// config.FieldProvider.
//
// It mirrors v11 PluginRegistry::configFieldsFor (app/common/plugin/
// PluginRegistry.php) with the three fixture slugs (demo/demo-second/
// demo-bad-hook) excluded, leaving the seven business plugins: adminloginbg,
// aicontent, aivideo, kanjutheme, lulutheme, mpt, socialws. The declarations
// are transcribed verbatim from each plugin's configFields() in the read-only
// PHP reference (plugin/<slug>/<*Plugin>.php): every key, type, default,
// secret flag, bound and options whitelist. Every declared type is one of the
// eight PluginRegistry::CONFIG_FIELD_TYPES vocabulary values, which the config
// package re-checks on every load (loadFields rejects an unknown declared type
// with ErrUnknownFieldType).
//
// The package is a pure data table: it does not scan directories, load code,
// touch a database or share a registry with the lifecycle package. It only
// implements config.FieldProvider; wiring the concrete config-table Store and
// the HTTP adapter stays with the integrator. The label/help/option_labels
// strings are i18n lookups in v11 (e.g. AivideoText::all / KanjuThemeText::
// all) and are deliberately not transcribed — the admin schema falls back to
// the key/option value, and the acceptance contract is about types, secrets,
// defaults and bounds, not display text.
package configfields

import (
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/config"
)

// Registry is the compile-time registry of built-in plugin config fields,
// keyed by slug. It is a data-only table, matching v11's "静态注册表"
// decision: no directory scanning and no runtime code loading.
type Registry struct {
	bySlug map[string][]config.Field
	order  []string
}

// Fields implements config.FieldProvider. It returns the declared fields for a
// slug in declaration order. An unregistered slug returns config.ErrUnknownPlugin
// (v11 ConfigService::assertKnownScope maps that to not_found / 404). The
// returned slice is a deep copy, so callers cannot mutate the registry's table.
func (r *Registry) Fields(slug string) ([]config.Field, error) {
	fields, ok := r.bySlug[slug]
	if !ok {
		return nil, fmt.Errorf("%w: %q", config.ErrUnknownPlugin, slug)
	}
	return cloneFields(fields), nil
}

// Has reports whether the slug is registered.
func (r *Registry) Has(slug string) bool {
	_, ok := r.bySlug[slug]
	return ok
}

// Slugs returns the registered slugs in declaration order.
func (r *Registry) Slugs() []string {
	return append([]string(nil), r.order...)
}

// Builtin returns the registry of the seven built-in business plugins. It is a
// compile-time constant table; each call returns an independent registry so
// callers never share mutable field slices.
func Builtin() *Registry {
	return &Registry{
		bySlug: map[string][]config.Field{
			"socialws":     socialwsFields(),
			"adminloginbg": adminloginbgFields(),
			"aicontent":    aicontentFields(),
			"mpt":          mptFields(),
			"aivideo":      aivideoFields(),
			"kanjutheme":   kanjuthemeFields(),
			"lulutheme":    luluthemeFields(),
		},
		order: []string{
			"socialws", "adminloginbg", "aicontent", "mpt", "aivideo", "kanjutheme", "lulutheme",
		},
	}
}

// i64 returns a pointer to v, used to build the Min/Max bounds of int and
// type_id fields. Each call allocates a fresh pointer so no two fields alias.
func i64(v int64) *int64 { return &v }

// cloneFields deep-copies a field slice (Options, OptionLabels and the Min/Max
// pointers), so the registry's table is never shared with callers.
func cloneFields(fields []config.Field) []config.Field {
	out := make([]config.Field, len(fields))
	copy(out, fields)
	for i := range out {
		if out[i].Min != nil {
			m := *out[i].Min
			out[i].Min = &m
		}
		if out[i].Max != nil {
			m := *out[i].Max
			out[i].Max = &m
		}
		if out[i].Options != nil {
			out[i].Options = append([]string(nil), out[i].Options...)
		}
		if out[i].OptionLabels != nil {
			cp := make(map[string]string, len(out[i].OptionLabels))
			for k, v := range out[i].OptionLabels {
				cp[k] = v
			}
			out[i].OptionLabels = cp
		}
	}
	return out
}

// aivideoFields transcribes plugin/aivideo/AivideoPlugin.php::configFields():
// 19 keys, api_key and cron_token are secret. max on string/url is the char
// length; min/max on int are inclusive value bounds (v10 addons/mpt config.php).
func aivideoFields() []config.Field {
	return []config.Field{
		{Key: "api_base", Type: config.TypeURL, Default: "", MaxLen: 255},
		{Key: "api_key", Type: config.TypeString, Default: "", MaxLen: 255, Secret: true},
		{Key: "timeout", Type: config.TypeInt, Default: int64(20), Min: i64(5), Max: i64(60)},
		{Key: "verify_ssl", Type: config.TypeBool, Default: true},
		{Key: "script_mode", Type: config.TypeEnum, Default: "template", Options: []string{"template", "llm", "remote"}},
		{Key: "play_from", Type: config.TypeString, Default: "aivideo", MaxLen: 20},
		{Key: "auto_writeback", Type: config.TypeBool, Default: true},
		{Key: "video_aspect", Type: config.TypeEnum, Default: "9:16", Options: []string{"9:16", "16:9", "1:1"}},
		{Key: "video_source", Type: config.TypeEnum, Default: "pexels", Options: []string{"pexels", "pixabay", "coverr", "local"}},
		{Key: "local_materials", Type: config.TypeStringList, Default: []string{}},
		{Key: "video_count", Type: config.TypeInt, Default: int64(1), Min: i64(1), Max: i64(3)},
		{Key: "video_clip_duration", Type: config.TypeInt, Default: int64(4), Min: i64(2), Max: i64(10)},
		{Key: "video_concat_mode", Type: config.TypeEnum, Default: "random", Options: []string{"random", "sequential"}},
		{Key: "voice_name", Type: config.TypeString, Default: "", MaxLen: 100},
		{Key: "subtitle_enabled", Type: config.TypeBool, Default: true},
		{Key: "bgm_type", Type: config.TypeEnum, Default: "random", Options: []string{"random", ""}},
		{Key: "poll_limit", Type: config.TypeInt, Default: int64(5), Min: i64(1), Max: i64(20)},
		{Key: "poll_fallback_enabled", Type: config.TypeBool, Default: true},
		{Key: "cron_token", Type: config.TypeString, Default: "", MaxLen: 128, Secret: true},
	}
}

// adminloginbgFields transcribes plugin/adminloginbg/AdminLoginBgPlugin.php::
// configFields(): image source (upload/wallpaper) and the selection mode
// (random/carousel/daily) plus the carousel interval hint.
func adminloginbgFields() []config.Field {
	return []config.Field{
		{Key: "source", Type: config.TypeEnum, Default: "upload", Options: []string{"upload", "wallpaper"}},
		{Key: "mode", Type: config.TypeEnum, Default: "random", Options: []string{"random", "carousel", "daily"}},
		{Key: "interval_seconds", Type: config.TypeInt, Default: int64(5), Min: i64(1), Max: i64(3600)},
	}
}

// aicontentFields transcribes plugin/aicontent/AicontentPlugin.php::
// configFields(): the total switch and the missing-field types whitelist. The
// types default mirrors the PHP SUPPORTED_TYPES order (title, summary, tag,
// body) — the four AiSuggestionType values this plugin may auto-enqueue.
func aicontentFields() []config.Field {
	return []config.Field{
		{Key: "enabled", Type: config.TypeBool, Default: false},
		{Key: "types", Type: config.TypeStringList, Default: []string{"title", "summary", "tag", "body"}},
	}
}

// mptFields transcribes plugin/mpt/MptPlugin.php::configFields(): the empty
// set. mpt has no global knobs — pricing lives in plugin_mpt_rule rows, so an
// empty field set is the legitimate v11 shape.
func mptFields() []config.Field {
	return []config.Field{}
}

// kanjuthemeFields transcribes plugin/kanjutheme/KanjuThemePlugin.php::
// configFields(): the short-drama / midnight / home-section type_id bindings,
// the home hero rows, and the watch-calendar knobs. max_items=0 in PHP means
// "no business limit" and maps to config.MaxItemsUnlimited.
func kanjuthemeFields() []config.Field {
	return []config.Field{
		{Key: "short_drama_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "midnight_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1, Multiple: true, MaxItems: config.MaxItemsUnlimited},
		{Key: "midnight_eth_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: config.MaxItemsUnlimited},
		{Key: "midnight_eth_cover", Type: config.TypeEnum, Default: "auto", Options: []string{"auto", "poster", "poster34", "wide", "full"}},
		{Key: "sec_watching_type_id", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 50},
		{Key: "sec_movie_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_hot_movie_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_kr_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_us_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_cn_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "home_bottom_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: config.MaxItemsUnlimited},
		{Key: "hero_hot_vod_ids", Type: config.TypeStringList, Default: []string{}, MaxItems: 12, ItemMaxLen: 20},
		{Key: "hero_suggest_chips", Type: config.TypeStringList, Default: []string{"AI漫剧"}, MaxItems: 8, ItemMaxLen: 40},
		{Key: "cal_auto_enabled", Type: config.TypeBool, Default: true},
		{Key: "cal_source_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 50},
		{Key: "cal_exclude_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 50},
		{Key: "cal_max_per_day", Type: config.TypeInt, Default: int64(0), Min: i64(0), Max: i64(500)},
		{Key: "cal_pins", Type: config.TypeStringList, Default: []string{}, MaxItems: 200, ItemMaxLen: 80},
		{Key: "cal_exclude_vod_ids", Type: config.TypeStringList, Default: []string{}, MaxItems: 200, ItemMaxLen: 20},
		{Key: "cal_channels", Type: config.TypeStringList, Default: []string{}, MaxItems: 4, ItemMaxLen: 120},
	}
}

// luluthemeFields transcribes plugin/lulutheme/LuluThemePlugin.php::
// configFields(): the live navigation switch, the home-section type_id/title
// pairs, the catalog tracks, the media_rows ad slots and the AI cases rows.
// max_items=0 in PHP maps to config.MaxItemsUnlimited.
func luluthemeFields() []config.Field {
	return []config.Field{
		{Key: "live_enabled", Type: config.TypeBool, Default: true},
		{Key: "series_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "short_drama_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_series_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_series_title", Type: config.TypeString, Default: "", MaxLen: 40},
		{Key: "sec_playing_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_playing_title", Type: config.TypeString, Default: "", MaxLen: 40},
		{Key: "sec_today_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_today_title", Type: config.TypeString, Default: "", MaxLen: 40},
		{Key: "sec_movie_type_id", Type: config.TypeTypeID, Default: int64(0), Min: i64(0), Mid: 1},
		{Key: "sec_movie_title", Type: config.TypeString, Default: "", MaxLen: 40},
		{Key: "sec_short_title", Type: config.TypeString, Default: "", MaxLen: 40},
		{Key: "feed_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 30},
		{Key: "catalog_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 20},
		{Key: "catalog_hot_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 20},
		{Key: "catalog_featured_type_ids", Type: config.TypeTypeID, Default: "", Min: i64(0), Mid: 1, Multiple: true, MaxItems: 20},
		{Key: "ad_home_grid_h", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_home_carousel", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_home_vip_grid", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_home_cat_banner", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_home_floating", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: 2},
		{Key: "ad_type_carousel", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_type_insert", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_series_icons", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ad_series_list", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: config.MaxItemsUnlimited},
		{Key: "ai_cases", Type: config.TypeMediaRows, Default: []map[string]any{}, MaxItems: 24, ItemMaxLen: 2000},
	}
}

// socialwsFields transcribes plugin/socialws/SocialWsPlugin.php::configFields():
// the per-domain (chat/pm/notify) throttle threshold and window. 0 disables the
// domain's throttle (v11 SocialRateLimiter "配置为 0 视为不限制").
func socialwsFields() []config.Field {
	return []config.Field{
		{Key: "chat_max", Type: config.TypeInt, Default: int64(30), Min: i64(0), Max: i64(100000)},
		{Key: "chat_window", Type: config.TypeInt, Default: int64(10), Min: i64(0), Max: i64(3600)},
		{Key: "pm_max", Type: config.TypeInt, Default: int64(20), Min: i64(0), Max: i64(100000)},
		{Key: "pm_window", Type: config.TypeInt, Default: int64(60), Min: i64(0), Max: i64(3600)},
		{Key: "notify_max", Type: config.TypeInt, Default: int64(60), Min: i64(0), Max: i64(100000)},
		{Key: "notify_window", Type: config.TypeInt, Default: int64(60), Min: i64(0), Max: i64(3600)},
	}
}
