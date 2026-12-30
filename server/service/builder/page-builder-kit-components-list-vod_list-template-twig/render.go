package vodlist

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model for the normal (non-search) branch.
type view struct {
	IsEmpty    bool
	Render     string
	CoverCls   string
	CoverStyle string
	Body       template.HTML // grid cards / slider / list rows / filmstrip
	Paging     template.HTML
	Empty      template.HTML
}

// Context mirrors the request params + current category id + search mode.
type Context struct {
	CurTypeID int
	By        string
	Order     string
	Class     string
	Area      string
	Lang      string
	Year      string
	Letter    string
	State     string
	Version   string
	WD        string
	Actor     string
	Director  string
	// SearchMode is non-empty on search pages ("art"/"manga"/"actor"/"website");
	// the body then delegates to the corresponding search list component.
	SearchMode string
	// RelVod is obj.vod_rel_vod (relation mode).
	RelVod string
	// VodID is obj.vod_id (relation mode "not" arg).
	VodID int
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// SearchChild renders the delegated search list (art/manga/actor/website).
	SearchChild func(w io.Writer, mode string, p Props) error
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *TypeCover
	// CoverClasses / CoverStyle mirror pb_cover_classes/style.
	CoverClasses func(card, ratio string) string
	CoverStyle   func(card, ratio string) string
	// Card renders the shared vod_card partial.
	Card func(w io.Writer, item Item) error
	// ListRow renders the shared row-line partial (list render).
	ListRow func(w io.Writer, item Item) error
	// ScrollRow renders the shared scroll_row partial.
	ScrollRow func(w io.Writer, content template.HTML, trackClass string, showArrows bool) error
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
	// Empty renders the shared empty_state partial.
	Empty func(w io.Writer) error
}

// Config is the full render input for vod_list.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the vod_list template into w for cfg. It mirrors the v11
// template: search-mode delegation, and (normal) the grid/slider/list/filmstrip
// dispatch with the cover override, paging or the empty state. It performs no
// I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()

	// Search-mode delegation.
	if cfg.Context.SearchMode != "" {
		if cfg.Resolvers != nil && cfg.Resolvers.SearchChild != nil {
			return cfg.Resolvers.SearchChild(w, cfg.Context.SearchMode, p)
		}
		return nil
	}

	usePaging := p.Paging
	typeID := resolveTypeID(p.Type, cfg.Context.CurTypeID)

	var tc *TypeCover
	if !p.Relation && !p.UniformCover && typeID > 0 && cfg.Resolvers != nil && cfg.Resolvers.TypeCover != nil {
		tc = cfg.Resolvers.TypeCover(typeID)
	}

	cover := effectiveCover(p, typeID, usePaging, tc)
	coverCls, coverStyle := "", ""
	if cover.PerItem {
		coverCls = "pb-cover pb-cover--per-item"
	} else if cfg.Resolvers != nil {
		if cfg.Resolvers.CoverClasses != nil {
			coverCls = cfg.Resolvers.CoverClasses(cover.Card, cover.Ratio)
		}
		if cfg.Resolvers.CoverStyle != nil {
			coverStyle = cfg.Resolvers.CoverStyle(cover.Card, cover.Ratio)
		}
	}

	if len(cfg.Items) == 0 {
		return tmpl.Execute(w, view{IsEmpty: true, Empty: renderEmpty(cfg.Resolvers)})
	}

	var body template.HTML
	switch p.Render {
	case RenderSlider:
		body = renderSlider(cfg.Resolvers, cfg.Items)
	case RenderList:
		body = renderList(cfg.Resolvers, cfg.Items)
	case RenderFilmstrip:
		body = renderCards(cfg.Resolvers, cfg.Items)
	default: // grid
		body = renderCards(cfg.Resolvers, cfg.Items)
	}

	var pagingHTML template.HTML
	if usePaging {
		pagingHTML = renderPaging(cfg.Resolvers)
	}

	return tmpl.Execute(w, view{
		Render:     p.Render,
		CoverCls:   coverCls,
		CoverStyle: coverStyle,
		Body:       body,
		Paging:     pagingHTML,
	})
}

func renderCards(r *Resolvers, items []Item) template.HTML {
	if r == nil || r.Card == nil {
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

func renderList(r *Resolvers, items []Item) template.HTML {
	if r == nil || r.ListRow == nil {
		return ""
	}
	var buf bytes.Buffer
	for _, it := range items {
		if err := r.ListRow(&buf, it); err != nil {
			return ""
		}
	}
	return template.HTML(buf.String())
}

func renderSlider(r *Resolvers, items []Item) template.HTML {
	if r == nil || r.ScrollRow == nil {
		return ""
	}
	content := renderCards(r, items)
	var buf bytes.Buffer
	if err := r.ScrollRow(&buf, content, "", true); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderPaging(r *Resolvers) template.HTML {
	if r == nil || r.Paging == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Paging(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderEmpty(r *Resolvers) template.HTML {
	if r == nil || r.Empty == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Empty(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
