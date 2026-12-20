package usernotifypanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_notify_panel template. It contains no actions: the v11
// template.twig reads no Twig variables and no `maccms.*`/`mac_url` bridge —
// it is a fully static shell whose notify rows are fetched and injected
// client-side by script.js ([data-mac-notify-page]). html/template therefore
// emits the markup verbatim (there is no dynamic value to escape and no
// injection surface).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Render writes the user_notify_panel shell (the v11
// page-builder-kit/components/member/user_notify_panel/template.twig markup)
// to w. It never performs I/O beyond writing to w and never mutates state, so
// concurrent and repeated calls are safe and byte-identical.
func Render(w io.Writer) error {
	return tmpl.Execute(w, nil)
}
