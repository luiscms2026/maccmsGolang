package secheading

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the sec_heading template. Every dynamic value is escaped
// contextually by html/template (title/unit/total in text context, the
// data-lang keys in attribute context), so a hostile string cannot inject
// markup.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model.
type view struct {
	Title     string // heading text
	TitleLang string // data-lang value for the title ("" = no attribute)
	Unit      string // counter suffix
	UnitLang  string // data-lang value for the unit ("" = no attribute)
	Total     string // optional count
	HasTotal  bool   // props.total defined and non-empty
}

// Render executes the sec_heading template into w for p. It mirrors the v11
// template: the root <h2> and title <span> are always emitted; title/unit carry
// data-lang only when their *_lang key passes the mac_i18n_key gate; the
// <small> total block appears only when total is defined and non-empty. It
// performs no I/O beyond writing to w.
func Render(w io.Writer, p Props, r *Resolvers) error {
	return tmpl.Execute(w, buildView(NormalizeProps(p), r))
}

// buildView resolves the render model, mirroring the template.twig `{% set %}`
// chain (defaults already applied by NormalizeProps).
func buildView(p Props, r *Resolvers) view {
	v := view{
		Title: p.Title,
		Unit:  p.Unit,
		Total: p.Total,
	}

	if p.TitleLang != "" && i18nKnown(r, p.Title, p.TitleLang) {
		v.TitleLang = p.TitleLang
	}
	if p.UnitLang != "" && i18nKnown(r, p.Unit, p.UnitLang) {
		v.UnitLang = p.UnitLang
	}
	// `props.total is defined and props.total != ''`: an undefined total and an
	// empty total both suppress the block, so `!= ""` is the faithful Go form.
	if p.Total != "" {
		v.HasTotal = true
	}

	return v
}

// i18nKnown mirrors the template's `title_lang and mac_i18n_key(title,
// title_lang)` / `unit_lang and mac_i18n_key(unit, unit_lang)` truthiness: true
// only when the resolver exists and reports the key as still-default.
func i18nKnown(r *Resolvers, text, key string) bool {
	return r != nil && r.I18nKey != nil && r.I18nKey(text, key) != ""
}
