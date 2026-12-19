package notifybelltemplate

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the notify_bell chrome-block template (the Go-native rewrite of
// page-builder-kit/components/chrome/notify_bell/template.twig). Its only two
// actions are {{.PathTpl}} and {{.NotifyURL}}; both are escaped by
// html/template in attribute context, and the href URL additionally passes the
// html/template URL-scheme filter.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Context carries the render-time values the v11 template reads from the
// shared Twig context. They are not designer props (component.json declares
// "props": {}), so they come from the SSR/bridge, not the page-builder
// designer.
type Context struct {
	// PathTpl is the template base URL (v11 maccms.path_tpl). Empty falls back
	// to DefaultPathTpl ("/template/_shared/starter/").
	PathTpl string
	// NotifyURL is the resolved notify-center link (v11 mac_url('user/notify')).
	// Empty falls back to DefaultNotifyURL ("/user/notify").
	NotifyURL string
}

// Render writes the notify_bell block markup to w, applying the v11 defaults
// for an empty PathTpl / NotifyURL. It never performs I/O beyond writing to w
// and never mutates state, so concurrent and repeated calls with equal input
// are safe and byte-identical.
func Render(w io.Writer, ctx Context) error {
	if ctx.PathTpl == "" {
		ctx.PathTpl = DefaultPathTpl
	}
	if ctx.NotifyURL == "" {
		ctx.NotifyURL = DefaultNotifyURL
	}
	return tmpl.Execute(w, ctx)
}
