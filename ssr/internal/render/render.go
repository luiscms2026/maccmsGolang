// Package render renders a typed page model with html/template.
//
// Templates are trusted, versioned assets embedded in this module. They never
// execute user code; html/template applies contextual escaping to every model
// field, so first-screen content is safe and readable without JavaScript.
package render

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed templates/*.html
var templatesFS embed.FS

// ErrUnknownTemplate reports a template name that is not in the trusted set.
var ErrUnknownTemplate = errors.New("unknown template")

var templates = template.Must(template.ParseFS(templatesFS, "templates/*.html"))

// Render executes the model's template into w. The model.Template name must
// match an embedded template file (for example "page.html").
func Render(w io.Writer, m page.Model) error {
	t := templates.Lookup(m.Template)
	if t == nil {
		return fmt.Errorf("%w: %s", ErrUnknownTemplate, m.Template)
	}
	return t.Execute(w, m)
}
