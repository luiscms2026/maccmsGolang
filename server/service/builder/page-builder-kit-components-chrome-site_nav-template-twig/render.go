package sitenav

import (
	"errors"
	"io"
)

// HeaderBarRenderer renders the shared site_header_bar fragment
// (page-builder-kit/shared/site_header_bar.twig, task F01019) for the resolved
// "with" params. site_nav's template.twig owns no header markup of its own: it
// only resolves the four params and `{% include … with {…} %}` the fragment, so
// the integrator wires this seam to the site_header_bar renderer (capturing the
// page context it needs inside the closure).
type HeaderBarRenderer func(w io.Writer, p Resolved) error

// Render resolves props + theme + site and delegates the header markup to the
// header-bar renderer, mirroring template.twig's "resolve, then include"
// structure. It returns an error when the header bar renderer is nil (the
// site_header_bar fragment is not wired) — it never fabricates a header.
func Render(w io.Writer, cfg Config, header HeaderBarRenderer) error {
	if header == nil {
		return errors.New("sitenav: header bar renderer is nil (site_header_bar fragment, task F01019, not wired)")
	}
	return header(w, Resolve(cfg))
}
