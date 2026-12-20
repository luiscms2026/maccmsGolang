package spacer

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the spacer template. The only dynamic value is the height token, and
// it is always one of the three fixed values (12px/24px/48px) produced by
// HeightPx, so there is no untrusted CSS length to inject; html/template still
// applies contextual CSS escaping in the style attribute.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved render model for the spacer template.
type view struct {
	// HeightPx is the resolved spacer height token ("12px"/"24px"/"48px").
	HeightPx string
}

// Render executes the spacer template into w for p, mirroring the v11
// template.twig `{% set %}` chain:
//
//	{% set size = props.size|default('md') %}
//	{% set heights = {'sm': '12px', 'md': '24px', 'lg': '48px'} %}
//	<div class="pb-spacer" style="height: {{ heights[size]|default('24px') }};"></div>
//
// An empty size resolves to md (default), and an unknown size falls back to
// the md height (24px). It performs no I/O beyond writing to w and is
// deterministic for a given input.
func Render(w io.Writer, p Props) error {
	p = NormalizeProps(p)
	return tmpl.Execute(w, view{HeightPx: HeightPx(p.Size)})
}
