package novelgenrenav

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// tabView is one rendered tab.
type tabView struct {
	Href  string
	On    bool
	Label string
	Lang  string
}

// view is the template data model.
type view struct {
	TypesMode bool
	Tabs      []tabView
}

// ModuleLabel is the mac_module_label(2) result.
type ModuleLabel struct {
	Name string
	Lang string
}

// Context mirrors the current category id the types-mode active-state reads.
type Context struct {
	CurTid int `json:"cur_tid"`
	CurPid int `json:"cur_pid"`
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// TopTypes resolves mac_top_types(2, max).
	TopTypes func(max int) []TypeItem
	// TypeURL resolves mac_url_type(t, {}, 'show').
	TypeURL func(t TypeItem) string
	// AllURL is the resolved 全部 href.
	AllURL func() string
	// IndexURL resolves mac_url('art/index').
	IndexURL func() string
	// ModuleLabel resolves mac_module_label(2).
	ModuleLabel func() ModuleLabel
}

// Config is the full render input for novel_genre_nav.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the novel_genre_nav template into w for cfg. It mirrors the
// v11 template: tabs-from-types mode (one tab per type, active on cur_tid or
// cur_pid) when there are ≥2 top-level types, otherwise the default 全部 / 小说
// pair. Every dynamic value is escaped contextually by html/template. It
// performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	active := p.Active

	tabsMax := p.Num
	if tabsMax < 2 {
		tabsMax = 2
	}

	topTypes := []TypeItem(nil)
	if p.TabsFromTypes && cfg.Resolvers != nil && cfg.Resolvers.TopTypes != nil {
		topTypes = cfg.Resolvers.TopTypes(tabsMax)
	}

	var v view
	if len(topTypes) >= 2 {
		v.TypesMode = true
		v.Tabs = make([]tabView, 0, len(topTypes))
		typeURL := func(t TypeItem) string { return "" }
		if cfg.Resolvers != nil && cfg.Resolvers.TypeURL != nil {
			typeURL = cfg.Resolvers.TypeURL
		}
		for _, t := range topTypes {
			on := t.TypeID == cfg.Context.CurTid || t.TypeID == cfg.Context.CurPid
			v.Tabs = append(v.Tabs, tabView{Href: typeURL(t), On: on, Label: t.TypeName})
		}
	} else {
		allURL := ""
		if cfg.Resolvers != nil && cfg.Resolvers.AllURL != nil {
			allURL = cfg.Resolvers.AllURL()
		}
		indexURL := ""
		if cfg.Resolvers != nil && cfg.Resolvers.IndexURL != nil {
			indexURL = cfg.Resolvers.IndexURL()
		}
		label := ModuleLabel{Name: "小说"}
		if cfg.Resolvers != nil && cfg.Resolvers.ModuleLabel != nil {
			label = cfg.Resolvers.ModuleLabel()
		}
		if label.Name == "" {
			label.Name = "小说"
		}
		v.Tabs = []tabView{
			{Href: allURL, On: active == "all", Label: "全部", Lang: "string_all"},
			{Href: indexURL, On: active == "novel", Label: label.Name, Lang: label.Lang},
		}
	}

	return tmpl.Execute(w, v)
}
