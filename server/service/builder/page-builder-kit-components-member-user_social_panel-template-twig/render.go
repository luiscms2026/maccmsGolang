package usersocialpanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_social_panel template. The only dynamic values are ApiBase
// (the data-api-base attribute) and UserID (the data-current-uid attribute),
// both escaped contextually by html/template: ApiBase in attribute context (a
// quoted break-out or unsafe scheme is neutralised), and UserID as a plain
// integer. The rest of the markup is the fixed v11 shell — tabs, workspace,
// empty state (with the shared empty_state_art SVG inlined) and the
// conversation composer — reproduced verbatim.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// DefaultPath is the maccms.path fallback. v11 hardcodes maccms.path to "/"
// (app/common/service/template/v10compat/V10PageContext.php), so api_base
// defaults to "/api.php".
const DefaultPath = "/"

// Config is the full render input for user_social_panel: the (empty) designer
// props, the site base path (maccms.path) and the current member id
// (user.user_id).
type Config struct {
	Props Props `json:"props"`

	// Path is maccms.path (the site base path). Empty defaults to "/". Unlike
	// order_list (whose template applies `|trim('/')`), this template
	// concatenates maccms.path directly (`{{ maccms.path }}api.php`), so a
	// subdir path keeps its trailing slash: "/subdir/" → "/subdir/api.php".
	Path string `json:"path,omitempty"`

	// UserID is user.user_id (the logged-in member id; 0 = guest, the
	// template's `user.user_id|default(0)` fallback).
	UserID int64 `json:"user_id,omitempty"`
}

// DefaultConfig returns the kit defaults: empty props, path "/" and uid 0
// (mirroring the v11 `user.user_id|default(0)` fallback).
func DefaultConfig() Config {
	return Config{
		Props: Props{},
		Path:  DefaultPath,
	}
}

// view is the fully-resolved template data model.
type view struct {
	ApiBase string // data-api-base value (maccms.path ~ "api.php")
	UserID  int64  // data-current-uid value (user.user_id|default(0))
}

// Render executes the user_social_panel template into w for cfg. It mirrors
// the v11 template: the api_base is maccms.path concatenated with "api.php"
// (no trim, faithful to `{{ maccms.path }}api.php`) and the current uid is
// user.user_id|default(0), and both are escaped by html/template. It performs
// no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's fallbacks. Path falls back to "/" (v11 maccms.path is always
// "/"), and UserID keeps its zero value (0 = guest).
func normalizeConfig(cfg Config) Config {
	if cfg.Path == "" {
		cfg.Path = DefaultPath
	}
	return cfg
}

// apiBase mirrors the v11 `{{ maccms.path }}api.php` (plain concatenation, no
// trim, no slash normalization).
func apiBase(path string) string {
	return path + "api.php"
}

func buildView(cfg Config) view {
	return view{
		ApiBase: apiBase(cfg.Path),
		UserID:  cfg.UserID,
	}
}
