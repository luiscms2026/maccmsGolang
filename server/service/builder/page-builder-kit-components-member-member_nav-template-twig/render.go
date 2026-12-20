package membernav

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the member_nav template. Every dynamic value except the icon bodies
// is escaped contextually by html/template (labels in text context, hrefs in
// URL context, ico/icon-name/lang in attribute context). The icon bodies are
// compile-time constants emitted as template.HTML (see icons.go).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// itemView is one resolved nav entry for the template.
type itemView struct {
	On          bool   // active highlight (is-on)
	AriaCurrent bool   // aria-current="page" (a subset of On for plays/buy)
	VIP         bool   // member-nav__link--vip modifier
	Href        string // resolved mac_url(model) href (URL-escaped)
	Ico         string // member-nav__ico--<ico> modifier
	IconName    string // ts-icon--<icon-name> modifier
	IconSVG     template.HTML
	Label       string // visible text (escaped by html/template)
	Lang        string // data-lang i18n key
}

// view is the template data model.
type view struct {
	Items []itemView
}

// Render executes the member_nav template into w for cfg. It mirrors the v11
// template: the active default chain (props.active → legacy active → "index")
// is applied, each fixed entry's "on"/aria-current flags are computed (exact
// equality against its match/aria-match slugs), the href is resolved via
// mac_url (or DefaultURL), and every dynamic value is escaped by html/template.
// It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

func buildView(cfg Config) view {
	active := effectiveActive(cfg.Props, cfg.Legacy)
	items := Items()
	itemsView := make([]itemView, 0, len(items))
	for _, it := range items {
		itemsView = append(itemsView, buildItem(it, active, cfg.Resolvers))
	}
	return view{Items: itemsView}
}

// effectiveActive mirrors the template's |default chain (p.active, then the
// legacy top-level active, then "index").
func effectiveActive(p Props, l Legacy) string {
	if p.Active != "" {
		return p.Active
	}
	if l.Active != "" {
		return l.Active
	}
	return ActiveDefault
}

func buildItem(it MenuItem, active string, r *Resolvers) itemView {
	return itemView{
		On:          contains(it.Match, active),
		AriaCurrent: contains(ariaMatch(it), active),
		VIP:         it.VIP,
		Href:        resolveURL(r, it.URLModel),
		Ico:         it.Ico,
		IconName:    it.IconName,
		IconSVG:     template.HTML(iconSVGBy[it.IconName]),
		Label:       it.Label,
		Lang:        it.Lang,
	}
}

// ariaMatch returns the aria-current slug set: the entry's AriaMatch when set,
// otherwise its Match list (the common case where is-on and aria-current share
// the same condition).
func ariaMatch(it MenuItem) []string {
	if it.AriaMatch != nil {
		return it.AriaMatch
	}
	return it.Match
}

// contains mirrors Twig `active == 'x'` / `active in [...]` for a string left
// operand: true iff active equals one of the slugs (exact equality, not
// substring).
func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// resolveURL resolves mac_url(model) via the resolver; a nil resolver falls
// back to DefaultURL.
func resolveURL(r *Resolvers, model string) string {
	if r != nil && r.URL != nil {
		return r.URL(model)
	}
	return DefaultURL(model)
}
