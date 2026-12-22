package filterchips

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// chipView is one rendered chip (全部 or a subtype).
type chipView struct {
	Href   string
	Active bool
	Soft   bool
	Lang   string // data-lang key (only the 全部 chip: "vod_all")
	Label  string
}

// view is the template data model.
type view struct {
	Label     string
	LabelLang string // data-lang key for the label span (guarded by LangKnown)
	Chips     []chipView
}

// Render executes the filter_chips template into w for cfg. It mirrors the v11
// subtype_row: the "全部" chip followed by one chip per subtype (soft
// "未分类" chips last), the fixed label 分类, and the data-filter-more toggle.
// With a nil Types resolver or an empty subtype list it writes nothing (the v11
// `{% if types %}` guard). Every dynamic value is escaped contextually by
// html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	flag := p.Flag

	if cfg.Resolvers == nil || cfg.Resolvers.Types == nil {
		return nil
	}
	types := cfg.Resolvers.Types()
	if len(types) == 0 {
		return nil
	}

	r := cfg.Resolvers
	soft := r.Soft
	if soft == nil {
		soft = func(t TypeItem) bool { return strings.Contains(t.TypeName, "未分类") }
	}

	allURL := ""
	if r.AllURL != nil {
		allURL = r.AllURL()
	}
	allActive := true
	if r.AllActive != nil {
		allActive = r.AllActive()
	}
	typeActive := func(t TypeItem) bool { return false }
	if r.TypeActive != nil {
		typeActive = r.TypeActive
	}
	typeURL := func(t TypeItem) string { return "" }
	if r.TypeURL != nil {
		typeURL = func(t TypeItem) string { return r.TypeURL(t, flag) }
	}

	chips := make([]chipView, 0, len(types)+1)
	chips = append(chips, chipView{Href: allURL, Active: allActive, Lang: "vod_all", Label: "全部"})
	for _, t := range types {
		if soft(t) {
			continue
		}
		chips = append(chips, chipView{Href: typeURL(t), Active: typeActive(t), Label: t.TypeName})
	}
	for _, t := range types {
		if !soft(t) {
			continue
		}
		chips = append(chips, chipView{Href: typeURL(t), Active: typeActive(t), Soft: true, Label: t.TypeName})
	}

	labelLang := ""
	if r.LangKnown != nil && r.LangKnown("分类", "string_show_zfl") {
		labelLang = "string_show_zfl"
	}

	return tmpl.Execute(w, view{Label: "分类", LabelLang: labelLang, Chips: chips})
}
