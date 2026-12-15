// Package lulutheme holds the lulutheme theme plugin's configuration slice for
// the live navigation entry switch, mirroring v11 plugin/lulutheme/
// LuluThemePlugin::configFields()["live_enabled"] and app/common/service/
// plugin/lulutheme/LuluThemeConfig::liveEnabled() (issue #2322
// "直播导航开关与直达分离").
//
// The switch does exactly one thing: it controls whether the theme navigation
// shows the "直播" (Live) entry. It never gates the live routes themselves —
// /live and /live/:id are core routes owned by the live domain (13 域), not
// lulutheme plugin routes, so they stay reachable for direct access and for
// links that are already indexed or shared, even when the navigation entry is
// hidden. Encoding that separation is the whole point of this slice.
//
// The package is a pure, self-contained slice: no database, cache, network or
// real data. It only turns the raw plugin.lulutheme.live_enabled config value
// into the two-part navigation decision the SSR/template layer consumes.
package lulutheme

// KeyLiveEnabled is the plugin.lulutheme config key for the live navigation
// entry switch (v11 configFields()["live_enabled"]).
const KeyLiveEnabled = "live_enabled"

// DefaultLiveEnabled is the field default when the key is absent (v11
// configFields()["live_enabled"]["default"] = true).
const DefaultLiveEnabled = true

// LiveEnabled reports whether the theme navigation should show the "直播"
// entry. It mirrors v11 LuluThemeConfig::liveEnabled():
//
//	$raw = $this->all()['live_enabled'] ?? true;
//	return $raw === true || $raw === 1 || $raw === '1';
//
// A nil raw (missing key or explicit null) enables, because the field defaults
// to true. true, the integer 1, or the string "1" enable; every other value —
// false, 0, "0", "", "true", floats, arrays, objects — disables, matching
// PHP's strict === comparison. The field is declared type "bool", so the
// config adapter supplies a bool; the integer/string forms are mirrored for
// the legacy values v11 itself accepts.
func LiveEnabled(raw any) bool {
	if raw == nil {
		return true
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		return v == "1"
	case int:
		return v == 1
	case int8:
		return v == 1
	case int16:
		return v == 1
	case int32:
		return v == 1
	case int64:
		return v == 1
	case uint:
		return v == 1
	case uint8:
		return v == 1
	case uint16:
		return v == 1
	case uint32:
		return v == 1
	case uint64:
		return v == 1
	default:
		return false
	}
}

// LiveNav is the two-part navigation decision for the lulu theme's live entry.
// It separates the navigation switch from route reachability (issue #2322):
//
//   - Show is whether the "直播" nav entry is rendered; it is the live_enabled
//     switch (LiveEnabled).
//   - Route is the target of the entry and the route direct visitors hit. It is
//     the constant "/live" and is never removed by the switch, so direct access
//     and previously indexed links keep working even when Show is false.
type LiveNav struct {
	Show  bool
	Route string
}

// LiveNavFor returns the live navigation decision for the raw live_enabled
// config value. Route is always "/live" regardless of the switch: the live
// pages are core routes, not lulutheme plugin routes, so toggling live_enabled
// hides only the navigation entry, never the pages.
func LiveNavFor(raw any) LiveNav {
	return LiveNav{Show: LiveEnabled(raw), Route: "/live"}
}
