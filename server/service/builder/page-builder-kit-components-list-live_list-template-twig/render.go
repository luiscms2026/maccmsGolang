package livelist

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the grid-wrapper template data model. The cards are injected verbatim
// as template.HTML (the shared live_card partial escapes its own output).
type view struct {
	CoverCls   string
	CoverStyle string
	Cards      template.HTML
}

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable".
type Resolvers struct {
	// CoverClasses mirrors pb_cover_classes(props) → class tokens.
	CoverClasses func(p Props) string
	// CoverStyle mirrors pb_cover_style(props) → style attr value ("" = none).
	CoverStyle func(p Props) string
	// Card renders the shared live_card partial for one item.
	Card func(w io.Writer, item LiveItem) error
	// Footer renders the shared list_footer partial (empty state when
	// hasItems is false, else paging when usePaging).
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// Config is the full render input for live_list.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []LiveItem `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the live_list template into w for cfg. It mirrors the v11
// template: the bili-grid wrapper (with the cover classes/style) is emitted only
// when there are items, one card per item via the shared live_card partial, and
// the shared list_footer (empty state or paging) is always emitted with the
// empty preset/title derived from use_paging. It performs no I/O beyond writing
// to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	usePaging := p.Paging

	var coverCls, coverStyle string
	if cfg.Resolvers != nil {
		if cfg.Resolvers.CoverClasses != nil {
			coverCls = cfg.Resolvers.CoverClasses(p)
		}
		if cfg.Resolvers.CoverStyle != nil {
			coverStyle = cfg.Resolvers.CoverStyle(p)
		}
	}

	// Grid (only when non-empty).
	if len(cfg.Items) > 0 {
		if err := tmpl.Execute(w, view{CoverCls: coverCls, CoverStyle: coverStyle, Cards: renderCards(cfg.Resolvers, cfg.Items)}); err != nil {
			return err
		}
	}

	// Footer (always; handles empty state or paging).
	emptyPreset, emptyTitle, emptyTitleLang := "", "暂无内容", "string_empty_default"
	if usePaging {
		emptyPreset, emptyTitle, emptyTitleLang = "filter", "暂无直播", "live_empty_default"
	}
	if cfg.Resolvers != nil && cfg.Resolvers.Footer != nil {
		return cfg.Resolvers.Footer(w, len(cfg.Items) > 0, usePaging, emptyPreset, emptyTitle, emptyTitleLang)
	}
	return nil
}

// renderCards renders one card per item through the shared live_card partial; a
// nil resolver (or any card error) yields an empty body.
func renderCards(r *Resolvers, items []LiveItem) template.HTML {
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
