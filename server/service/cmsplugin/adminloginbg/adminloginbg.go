// Package adminloginbg implements the D07 background-login plugin slice: the
// background-image selection strategy and its fallbacks, shared by the public
// endpoint `GET /api/admin-login-bg` and the admin login-page hook
// `admin.login_page.data` (`ext.adminloginbg`).
//
// It mirrors v11 plugin/adminloginbg/AdminLoginBgPlugin.php and
// app/common/service/plugin/adminloginbg/AdminLoginBgQueryService.php: one
// query strategy (`Present`) serves both call sites, so the random/carousel/
// daily selection and the wallpaper/upload source switch are implemented
// exactly once and never duplicated.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through small injected capabilities — the plugin status, the
// plugin.adminloginbg config scope, the enabled image rows and the annex
// URL resolution — so a later GORM/storage adapter can wire the `plugin`,
// `plugin_adminloginbg_image` and `annex` tables without touching this
// package. Tests run against in-memory implementations with synthetic values
// only; the wallpaper constant is a format string (v11 only does string
// concatenation via sprintf, no network call is made).
//
// Selection/fallback rules mirrored from v11 AdminLoginBgQueryService::present():
//
//   - the plugin must be enabled (plugin.status == 2); otherwise the result is
//     `images: []` — the same check guards both the hook path (which the
//     dispatcher already filters to enabled plugins) and the independent public
//     route, so disabling/uninstalling the plugin empties both.
//   - source=wallpaper (issue #756): always a single external wallpaper; daily
//     picks `Ymd % 4000`, every other mode (including carousel) falls back to
//     `1 + rand % 4000`; uploaded rows are never consulted.
//   - source=upload (factory default): only status=1 rows, ordered by
//     sort ASC, id ASC; an empty set is the "no selectable image" fallback
//     (`images: []`); carousel returns all of them, daily returns the
//     `Ymd % len`-th, anything else returns one at a random index.
//   - a selected row whose annex no longer exists is skipped (not an error),
//     so a dangling reference never breaks the whole response.
package adminloginbg

// Image-source config values, mirroring AdminLoginBgPlugin::configFields().
const (
	// SourceUpload is the factory-default source: pick from the admin-uploaded
	// `plugin_adminloginbg_image` rows.
	SourceUpload = "upload"
	// SourceWallpaper selects the external wallpaper site (issue #756, v10
	// addons/adminloginbg).
	SourceWallpaper = "wallpaper"
)

// Selection-mode config values, mirroring AdminLoginBgPlugin::configFields().
const (
	// ModeRandom returns a single randomly chosen image (the factory default).
	ModeRandom = "random"
	// ModeCarousel returns every enabled image in sort/id order; the frontend
	// cycles through them itself.
	ModeCarousel = "carousel"
	// ModeDaily returns the same image for a whole day (`Ymd % N`).
	ModeDaily = "daily"
)

// Config defaults, mirroring the `default` values of AdminLoginBgPlugin::
// configFields().
const (
	// DefaultSource is the factory image source.
	DefaultSource = SourceUpload
	// DefaultMode is the factory selection mode.
	DefaultMode = ModeRandom
	// DefaultIntervalSeconds is the factory carousel interval hint (informational
	// only; the plugin never makes a decision from it).
	DefaultIntervalSeconds = 5
)

// Wallpaper source constants, mirroring AdminLoginBgQueryService. The URL is a
// v10-preserved format string: the plugin builds it with sprintf and never
// fetches it.
const (
	// WallpaperURL is the v10 wallpaper address; the %d is the 1-based index.
	WallpaperURL = "https://img.infinitynewtab.com/wallpaper/%d.jpg"
	// WallpaperCount is the v10 wallpaper sequence range (1..4000).
	WallpaperCount = 4000
)

// Config is the resolved `plugin.adminloginbg` scope for one request. Source and
// Mode are the enum values above; IntervalSeconds is carried for completeness
// but is informational only (the frontend reads it, the plugin does not).
type Config struct {
	Source          string
	Mode            string
	IntervalSeconds int
}

// DefaultConfig returns the factory configuration: source=upload, mode=random,
// interval_seconds=5.
func DefaultConfig() Config {
	return Config{
		Source:          DefaultSource,
		Mode:            DefaultMode,
		IntervalSeconds: DefaultIntervalSeconds,
	}
}

// Image is one selected background image in the public response shape. It leaks
// nothing internal (no annex_id/id/sort/status/mode/interval_seconds), matching
// v11's `{url, copyright}` field set.
type Image struct {
	URL       string `json:"url"`
	Copyright string `json:"copyright"`
}

// Result is the response body of the shared query strategy: exactly one
// `images` key, never null.
type Result struct {
	Images []Image `json:"images"`
}

// ImageRow is one `plugin_adminloginbg_image` row. Sort and Status mirror the
// column types (int signed, tinyint unsigned); AnnexID references annex.id.
type ImageRow struct {
	ID        int64
	AnnexID   int64
	Copyright string
	Sort      int32
	Status    int8
}
