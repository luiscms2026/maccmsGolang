package orderlist

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the order_list template. The only dynamic values are ApiBase
// (data-api-base attribute) and ScriptSrc (the deferred script.js src), both
// escaped contextually by html/template: ApiBase in attribute context, and
// ScriptSrc in URL attribute context (an unsafe scheme such as javascript: is
// neutralised). The markup is otherwise the fixed v11 shell.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// DefaultPath is the maccms.path fallback. v11 hardcodes maccms.path to "/"
// (V10PageContext.php), so api_base defaults to "/api.php".
const DefaultPath = "/"

// ScriptRelPath is the script.js path appended to maccms.path_tpl (the theme
// asset base). The v11 maccms.path_tpl|default fallback is empty, so an
// unset PathTpl yields this bare relative path.
const ScriptRelPath = "page-builder-components/order_list/script.js"

// Config is the full render input for order_list: the (empty) designer props,
// the site base path (maccms.path) and the theme asset base (maccms.path_tpl).
type Config struct {
	Props Props `json:"props"`

	// Path is maccms.path (the site base path). Empty defaults to "/", so the
	// api_base is "/api.php"; a value like "/subdir/" yields "subdir/api.php".
	Path string `json:"path,omitempty"`

	// PathTpl is maccms.path_tpl (the theme asset base URL). Empty stays empty
	// (the v11 `maccms.path_tpl|default('')` fallback), so the script src is
	// the relative "page-builder-components/order_list/script.js".
	PathTpl string `json:"path_tpl,omitempty"`
}

// DefaultConfig returns the kit defaults: empty props, path "/" and empty
// path_tpl (mirroring the v11 maccms.path_tpl|default empty-string fallback).
func DefaultConfig() Config {
	return Config{
		Props:   Props{},
		Path:    DefaultPath,
		PathTpl: "",
	}
}

// view is the fully-resolved template data model.
type view struct {
	ApiBase   string // data-api-base value (trim(path, "/") + "/api.php")
	ScriptSrc string // path_tpl + ScriptRelPath
}

// Render executes the order_list template into w for cfg. It mirrors the v11
// template: the api_base is derived from maccms.path (trim + "/api.php") and
// the script src from maccms.path_tpl (default empty), and both are escaped by
// html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `|default` chains. PathTpl deliberately stays empty when unset
// (v11 maccms.path_tpl|default, the empty-string fallback).
func normalizeConfig(cfg Config) Config {
	if cfg.Path == "" {
		cfg.Path = DefaultPath
	}
	return cfg
}

// apiBase mirrors the v11 `maccms.path|trim('/') ~ '/api.php'`: trim all
// leading/trailing "/" from the path, then append "/api.php".
func apiBase(path string) string {
	return strings.Trim(path, "/") + "/api.php"
}

// scriptSrc mirrors the v11 `_tpl ~ 'page-builder-components/order_list/script.js'`.
func scriptSrc(pathTpl string) string {
	return pathTpl + ScriptRelPath
}

func buildView(cfg Config) view {
	return view{
		ApiBase:   apiBase(cfg.Path),
		ScriptSrc: scriptSrc(cfg.PathTpl),
	}
}
