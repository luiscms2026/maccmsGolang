package sorthitsinline

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the sort-hits inline SVG body. It contains no actions: the icon
// is a fixed fragment, so html/template emits the markup verbatim (there is no
// dynamic value to escape and no escaping surface).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Render writes the sort-hits inline SVG body (the v11
// sort-hits.inline.twig fragment) to w. It never performs I/O beyond
// writing to w and never mutates state, so concurrent and repeated calls are
// safe and byte-identical.
func Render(w io.Writer) error {
	return tmpl.Execute(w, nil)
}
