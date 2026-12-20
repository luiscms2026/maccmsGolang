package memberhubmenu

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the member_hub_menu template. Every dynamic value except the icon
// bodies is escaped contextually by html/template (labels in text context,
// hrefs in URL context, ico/icon-name/lang in attribute context). The icon
// bodies are compile-time constants emitted as template.HTML (see icons.go).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// itemView is one resolved menu entry for the template.
type itemView struct {
	On       bool   // active highlight (is-on + aria-current="page")
	Href     string // resolved mac_url(model) href (URL-escaped)
	Ico      string // member-hub-menu__ico--<ico> modifier
	IconName string // ts-icon--<icon-name> modifier
	IconSVG  template.HTML
	Label    string // visible text (escaped by html/template)
	Lang     string // data-lang i18n key
}

// view is the template data model.
type view struct {
	Arrow template.HTML // chevron-right inline body (constant)
	Items []itemView
}

// Render executes the member_hub_menu template into w for cfg. It mirrors the
// v11 template: the active default chain (props.active → legacy active → "") is
// applied, each fixed entry's "on" flag is computed (active in match), the href
// is resolved via mac_url (or DefaultURL), and every dynamic value is escaped
// by html/template. It performs no I/O beyond writing to w.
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
	return view{Arrow: template.HTML(iconSVGBy["chevron-right"]), Items: itemsView}
}

// effectiveActive mirrors the template's |default chain (p.active, then the
// legacy top-level active, then the empty string).
func effectiveActive(p Props, l Legacy) string {
	if p.Active != "" {
		return p.Active
	}
	return l.Active
}

func buildItem(it MenuItem, active string, r *Resolvers) itemView {
	return itemView{
		On:       contains(it.Match, active),
		Href:     resolveURL(r, it.URLModel),
		Ico:      it.Ico,
		IconName: it.IconName,
		IconSVG:  template.HTML(iconSVGBy[it.IconName]),
		Label:    it.Label,
		Lang:     it.Lang,
	}
}

// contains mirrors Twig `active in it.match` for a string left operand: true
// iff active equals one of the slugs (exact equality, not substring).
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
