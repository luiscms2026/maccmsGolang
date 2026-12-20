package cardslisttemplate

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the cards_list member-block template (the Go-native rewrite of
// page-builder-kit/components/member/cards_list/template.twig). Its only two
// dynamic actions are {{.APIBase}} (attribute context) and {{.ScriptSrc}}
// (script-src URL context); both are escaped by html/template, and the script
// src additionally passes the html/template URL-scheme filter.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Context carries the render-time values the v11 template reads from the
// shared Twig context. They are not designer props (component.json declares
// "props": {}), so they come from the SSR/bridge, not the page-builder
// designer.
type Context struct {
	// Path is the site base path (v11 maccms.path). data-api-base is computed
	// as trim(Path, "/") + "/api.php". Empty falls back to DefaultPath ("/").
	Path string
	// PathTpl is the theme asset base URL (v11 maccms.path_tpl). The
	// <script src> is PathTpl + "page-builder-components/cards_list/script.js".
	// Empty yields a bare relative script src (no fallback, per the v11
	// `maccms.path_tpl|default('')`).
	PathTpl string
}

// view is the template data model.
type view struct {
	// APIBase is the data-api-base attribute value (trim(Path, "/") +
	// "/api.php").
	APIBase string
	// ScriptSrc is the <script src> value (PathTpl +
	// "page-builder-components/cards_list/script.js").
	ScriptSrc string
}

// Render writes the cards_list block markup to w, applying the v11 defaults
// for an empty Path / PathTpl. It never performs I/O beyond writing to w and
// never mutates state, so concurrent and repeated calls with equal input are
// safe and byte-identical.
func Render(w io.Writer, ctx Context) error {
	return tmpl.Execute(w, buildView(ctx))
}

// buildView resolves the render model, mirroring the template.twig
// `{% set %}` chain:
//
//	{% set _tpl = maccms.path_tpl|default('') %}
//	{% set api_base = maccms.path|trim('/') ~ '/api.php' %}
func buildView(ctx Context) view {
	path := ctx.Path
	if path == "" {
		path = DefaultPath
	}
	// Twig trim('/') strips every leading/trailing '/' (same semantics as
	// strings.Trim(s, "/")); concatenated with "/api.php".
	apiBase := strings.Trim(path, "/") + "/api.php"

	scriptSrc := ctx.PathTpl + "page-builder-components/cards_list/script.js"

	return view{APIBase: apiBase, ScriptSrc: scriptSrc}
}
