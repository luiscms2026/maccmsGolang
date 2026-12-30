package novelcatalog

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Item is one already-fetched novel row (mac_art list element) passed opaquely
// to the card partial.
type Item = any

// Context mirrors the runtime values the template reads (novel_filter + the
// art index/search URLs).
type Context struct {
	// Filter is novel_filter (tid / sub / by).
	Filter Filter
	// BaseURL is mac_url('art/index').
	BaseURL string
	// SearchURL is mac_url('art/search').
	SearchURL string
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// TopTypes resolves mac_top_types(2, 16).
	TopTypes func() []TypeItem
	// SubTypes resolves mac_type({mid:2, parent:tid}).
	SubTypes func(tid int) []TypeItem
	// Card renders the shared novel_book_row_card partial for one item.
	Card func(w io.Writer, item Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// Config is the full render input for novel_catalog.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	Total     int        `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps(), Context: Context{BaseURL: "art/index", SearchURL: "art/search"}}
}

type tabView struct {
	Href  string
	On    bool
	Label string
}

type pillView struct {
	Href  string
	On    bool
	Label string
	Lang  string
}

type sortView struct {
	Href  string
	On    bool
	Label string
	Lang  string
}

type view struct {
	SearchAction string
	ShowSearch   bool
	ShowCount    bool
	Tabs         []tabView
	HasSubTypes  bool
	Pills        []pillView
	Sorts        []sortView
	Count        int
	Cards        template.HTML
}

// Render executes the novel_catalog template into w for cfg. It mirrors the v11
// template: tabs (top types), search bar, sub-category pills, sort row, count
// line and the card list, plus the shared list_footer. It performs no I/O
// beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	defaultBy := p.DefaultBy

	showSearch := true
	if p.ShowSearch != nil {
		showSearch = *p.ShowSearch
	}
	showCount := true
	if p.ShowCount != nil {
		showCount = *p.ShowCount
	}

	topTypes := []TypeItem(nil)
	if cfg.Resolvers != nil && cfg.Resolvers.TopTypes != nil {
		topTypes = cfg.Resolvers.TopTypes()
	}

	curTid := cfg.Context.Filter.Tid
	if curTid == 0 && len(topTypes) > 0 {
		curTid = topTypes[0].TypeID
	}
	curSub := cfg.Context.Filter.Sub
	curBy := strings.TrimSpace(cfg.Context.Filter.By)
	if curBy == "" {
		curBy = defaultBy
	}
	// The by param is omitted from tab/pill URLs when it equals the default.
	urlBy := ""
	if curBy != defaultBy {
		urlBy = curBy
	}

	base := cfg.Context.BaseURL
	if base == "" {
		base = "art/index"
	}

	tabs := make([]tabView, 0, len(topTypes))
	for _, t := range topTypes {
		tabs = append(tabs, tabView{
			Href:  nvURL(base, t.TypeID, 0, urlBy),
			On:    curTid == t.TypeID,
			Label: t.TypeName,
		})
	}

	subTypes := []TypeItem(nil)
	if curTid > 0 && cfg.Resolvers != nil && cfg.Resolvers.SubTypes != nil {
		subTypes = cfg.Resolvers.SubTypes(curTid)
	}
	hasSubTypes := len(subTypes) > 0
	pills := make([]pillView, 0, len(subTypes)+1)
	if hasSubTypes {
		pills = append(pills, pillView{Href: nvURL(base, curTid, 0, urlBy), On: curSub == 0, Label: "全部", Lang: "string_all"})
		for _, st := range subTypes {
			pills = append(pills, pillView{Href: nvURL(base, curTid, st.TypeID, urlBy), On: curSub == st.TypeID, Label: st.TypeName})
		}
	}

	sorts := make([]sortView, 0, len(sortItems))
	for _, s := range sortItems {
		sorts = append(sorts, sortView{
			Href:  nvURL(base, curTid, curSub, s.Key),
			On:    curBy == s.Key,
			Label: s.Label,
			Lang:  s.Lang,
		})
	}

	count := cfg.Total
	if count <= 0 {
		count = len(cfg.Items)
	}

	v := view{
		SearchAction: strings.Split(cfg.Context.SearchURL, "?")[0],
		ShowSearch:   showSearch,
		ShowCount:    showCount,
		Tabs:         tabs,
		HasSubTypes:  hasSubTypes,
		Pills:        pills,
		Sorts:        sorts,
		Count:        count,
		Cards:        renderCards(cfg.Resolvers, cfg.Items),
	}
	if err := tmpl.Execute(w, v); err != nil {
		return err
	}

	// Footer (always; the list_footer handles paging or the empty state).
	if cfg.Resolvers != nil && cfg.Resolvers.Footer != nil {
		return cfg.Resolvers.Footer(w, len(cfg.Items) > 0, true, "filter", "暂无符合条件的小说", "pb_novel_empty_filter")
	}
	return nil
}

// renderCards renders one card per item through the shared novel_book_row_card
// partial.
func renderCards(r *Resolvers, items []Item) template.HTML {
	if r == nil || r.Card == nil || len(items) == 0 {
		return ""
	}
	var buf bytes.Buffer
	for _, it := range items {
		if err := r.Card(&buf, it); err != nil {
			return ""
		}
	}
	return template.HTML(buf.String())
}
