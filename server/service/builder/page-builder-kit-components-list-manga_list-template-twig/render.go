package mangalist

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

// view is the template data model. Cards are injected verbatim as template.HTML
// (the shared manga_card partial escapes its own output).
type view struct {
	SearchCount bool
	Count       int
	WD          string
	IsSlider    bool
	CoverCls    string
	CoverStyle  string
	Cards       template.HTML
}

// Context mirrors the request params + current category id the template reads.
type Context struct {
	// TypeID is the current category id (type.id|default(obj.type_id)).
	TypeID int
	// By / Order are param.by / param.order ("" when absent).
	By    string
	Order string
	// Class / Letter / WD are the paging filters (param.*).
	Class  string
	Letter string
	WD     string
}

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable".
type Resolvers struct {
	// TypeCover resolves mac_type_cover(type_id) → cover override.
	TypeCover func(typeID int) *TypeCover
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p Props) string
	// Card renders the shared manga_card partial for one item.
	Card func(w io.Writer, item Item) error
	// Footer renders the shared list_footer partial (empty state when hasItems
	// is false, else paging when usePaging).
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// Config is the full render input for manga_list.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	Total     int        `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the manga_list template into w for cfg. It mirrors the v11
// template: by/order prefer request params, num grid-rounds when paging +
// non-slider, the type-cover overrides card/ratio, the body (search count +
// grid/slider cards) renders when non-empty, and the shared list_footer is
// always emitted. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	typeID := resolveTypeID(p.Type, cfg.Context.TypeID)

	// Cover override (type-cover) when not uniform and type_id > 0.
	coverProps := p
	if !p.UniformCover && typeID > 0 && cfg.Resolvers != nil && cfg.Resolvers.TypeCover != nil {
		if tc := cfg.Resolvers.TypeCover(typeID); tc != nil {
			if tc.Orient == "h" {
				coverProps.Card = CardPosterH
			} else {
				coverProps.Card = CardPosterV
			}
			if tc.Ratio != "" {
				coverProps.Ratio = tc.Ratio
			}
		}
	}

	coverCls, coverStyle := "", ""
	if cfg.Resolvers != nil {
		if cfg.Resolvers.CoverClasses != nil {
			coverCls = cfg.Resolvers.CoverClasses(coverProps)
		}
		if cfg.Resolvers.CoverStyle != nil {
			coverStyle = cfg.Resolvers.CoverStyle(coverProps)
		}
	}

	isSlider := p.Render == RenderSlider

	if len(cfg.Items) > 0 {
		count := cfg.Total
		if count <= 0 {
			count = len(cfg.Items)
		}
		v := view{
			SearchCount: p.PageURL == "manga/search",
			Count:       count,
			WD:          cfg.Context.WD,
			IsSlider:    isSlider,
			CoverCls:    coverCls,
			CoverStyle:  coverStyle,
			Cards:       renderCards(cfg.Resolvers, cfg.Items),
		}
		if err := tmpl.Execute(w, v); err != nil {
			return err
		}
	}

	// Footer (always; empty state or paging).
	emptyTitle := p.EmptyTitle
	emptyTitleLang := p.EmptyTitleLang
	if emptyTitle == "" {
		if p.Paging {
			emptyTitle, emptyTitleLang = "暂无符合条件的漫画", "pb_manga_empty_filter"
		} else {
			emptyTitle, emptyTitleLang = "暂无内容", "string_empty_default"
		}
	}
	emptyPreset := ""
	if p.Paging {
		emptyPreset = "filter"
	}
	if cfg.Resolvers != nil && cfg.Resolvers.Footer != nil {
		return cfg.Resolvers.Footer(w, len(cfg.Items) > 0, p.Paging, emptyPreset, emptyTitle, emptyTitleLang)
	}
	return nil
}

// requestBy mirrors `param.by|default(props.by|default('time'))`.
func requestBy(c Context, p Props) string {
	if v := strings.TrimSpace(c.By); v != "" {
		return v
	}
	return p.By
}

// requestOrder mirrors `param.order` (lowercased, coerced to asc/desc) falling
// back to props.order.
func requestOrder(c Context, p Props) string {
	v := strings.ToLower(strings.TrimSpace(c.Order))
	if v != OrderAsc && v != OrderDesc {
		return p.Order
	}
	return v
}

// renderCards renders one card per item through the shared manga_card partial.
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
