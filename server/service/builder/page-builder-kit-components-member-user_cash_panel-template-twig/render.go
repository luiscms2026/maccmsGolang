package usercashpanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_cash_panel template. The only dynamic value is the
// data-api-base attribute, which html/template escapes in attribute context, so
// a hostile maccms.path cannot inject markup or break out of the attribute. All
// other markup and the static data-lang / data-lang-placeholder / placeholder /
// data-step i18n and JS contract keys are data-independent constants reproduced
// verbatim from the v11 Twig source.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model. The v11 template has a single
// static shell; its one dynamic value is the data-api-base attribute.
type view struct {
	// APIBase is data-api-base = maccms.path + "api.php".
	APIBase string
}

// Render executes the user_cash_panel template into w for cfg. It mirrors the
// v11 template: the site base path is defaulted (empty → "/"), the
// data-api-base value is built by literal concatenation, and the single dynamic
// value is escaped by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	return view{APIBase: apiBase(cfg.Path)}
}
