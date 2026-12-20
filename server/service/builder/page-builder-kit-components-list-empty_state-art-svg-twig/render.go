package artsvg

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the empty_state themeable illustration SVG body. It contains no
// actions: the illustration is a fixed fragment, so html/template emits the
// markup verbatim (there is no dynamic value to escape and no escaping
// surface). The themeable colors are CSS-level (var(--c-accent) /
// color-mix(...)) and resolve in the browser, never in this package.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Render writes the empty_state themeable illustration SVG body (the v11
// art.svg.twig fragment) to w. It never performs I/O beyond writing to w and
// never mutates state, so concurrent and repeated calls are safe and
// byte-identical.
func Render(w io.Writer) error {
	return tmpl.Execute(w, nil)
}
