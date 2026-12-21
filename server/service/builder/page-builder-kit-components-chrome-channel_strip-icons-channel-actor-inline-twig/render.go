package channelactorinline

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the channel-actor inline SVG body (a fixed fragment with no actions).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Render writes the channel-actor inline SVG body (the v11
// channel-actor.inline.twig fragment) to w.
func Render(w io.Writer) error {
	return tmpl.Execute(w, nil)
}
