package pagehero

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the page_hero template. Every dynamic value is escaped contextually
// by html/template (kicker/title/desc/label in text context, title_id and the
// data-lang/rel keys in attribute context, and the action href in URL
// context), so a hostile string or URL cannot inject markup.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// actionView is one resolved action link.
type actionView struct {
	Ghost bool   // variant == "ghost"
	Href  string // a.href|default('#')
	Lang  string // a.lang (verbatim data-lang value)
	Rel   string // a.rel (emitted only when non-empty)
	Label string // a.label|default('')
}

// view is the template data model.
type view struct {
	Kicker     string
	KickerLang string // data-lang value for the kicker ("" = no attribute)
	Title      string
	TitleID    string // id attribute ("" = no attribute)
	TitleLang  string // data-lang value for the title ("" = no attribute)
	Desc       string
	Actions    []actionView

	HasKicker  bool
	HasTitle   bool
	HasDesc    bool
	HasActions bool
}

// Render executes the page_hero template into w for p. It mirrors the v11
// template: each optional block is emitted only when its prop is non-empty
// (Twig `{% if %}`), kicker/title carry data-lang only when their *_lang key
// passes the mac_i18n_key gate, and each action's href defaults to "#", its
// variant to "primary" (only "ghost" adds a modifier) and rel/lang are emitted
// only when non-empty. It performs no I/O beyond writing to w.
func Render(w io.Writer, p Props, r *Resolvers) error {
	return tmpl.Execute(w, buildView(p, r))
}

// buildView resolves the render model, mirroring the template.twig
// `{% set %}` chain.
func buildView(p Props, r *Resolvers) view {
	v := view{
		Kicker:    p.Kicker,
		Title:     p.Title,
		TitleID:   p.TitleID,
		Desc:      p.Desc,
		HasKicker: p.Kicker != "",
		HasTitle:  p.Title != "",
		HasDesc:   p.Desc != "",
	}

	if p.KickerLang != "" && i18nKnown(r, p.Kicker, p.KickerLang) {
		v.KickerLang = p.KickerLang
	}
	if p.TitleLang != "" && i18nKnown(r, p.Title, p.TitleLang) {
		v.TitleLang = p.TitleLang
	}

	if len(p.Actions) > 0 {
		v.HasActions = true
		v.Actions = make([]actionView, 0, len(p.Actions))
		for _, a := range p.Actions {
			href := a.Href
			if href == "" {
				href = "#"
			}
			v.Actions = append(v.Actions, actionView{
				Ghost: a.Variant == "ghost",
				Href:  href,
				Lang:  a.Lang,
				Rel:   a.Rel,
				Label: a.Label,
			})
		}
	}

	return v
}

// i18nKnown mirrors the template's `kicker_lang and mac_i18n_key(kicker,
// kicker_lang)` / `title_lang and mac_i18n_key(title, title_lang)` truthiness:
// true only when the resolver exists and reports the key as still-default.
func i18nKnown(r *Resolvers, text, key string) bool {
	return r != nil && r.I18nKey != nil && r.I18nKey(text, key) != ""
}
