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
	defaultactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/actor"
	kanjuactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/actor"
	luluactor "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/actor"
)

//go:embed templates/*.html
var templatesFS embed.FS

// ErrUnknownTemplate reports a template name that is not in the trusted set.
var ErrUnknownTemplate = errors.New("unknown template")

var templates = template.Must(template.ParseFS(templatesFS, "templates/*.html"))

// Render executes the model's template into w. Actor pages (template
// <theme>/actor/{index,detail}) are dispatched to the per-theme actor adapter
// entry points (RenderIndex/RenderDetail); every other template must match an
// embedded templates/*.html file.
func Render(w io.Writer, m page.Model) error {
	switch m.Template {
	case "default/actor/index":
		return defaultactor.RenderIndex(w, m)
	case "default/actor/detail":
		return defaultactor.RenderDetail(w, m)
	case "kanju/actor/index":
		return kanjuactor.RenderIndex(w, m)
	case "kanju/actor/detail":
		return kanjuactor.RenderDetail(w, m)
	case "lulu/actor/index":
		return luluactor.RenderIndex(w, m)
	case "lulu/actor/detail":
		return luluactor.RenderDetail(w, m)
	}
	t := templates.Lookup(m.Template)
	if t == nil {
		return fmt.Errorf("%w: %s", ErrUnknownTemplate, m.Template)
	}
	return t.Execute(w, m)
}
