package channelroleinline

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the channel-role inline SVG body (a fixed fragment with no actions).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Render writes the channel-role inline SVG body (the v11
// channel-role.inline.twig fragment) to w.
func Render(w io.Writer) error {
	return tmpl.Execute(w, nil)
}
