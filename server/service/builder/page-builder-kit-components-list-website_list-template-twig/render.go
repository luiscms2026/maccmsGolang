package websitelist

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the rows-wrapper template data model.
type view struct {
	CoverCls   string
	CoverStyle string
	Cards      template.HTML
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *TypeCover
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p Props) string
	// Card renders the shared site_row partial for one item.
	Card func(w io.Writer, item Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// Config is the full render input for website_list.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// Context mirrors the current category id.
type Context struct {
	CurTypeID int
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the website_list template into w for cfg. It mirrors the v11
// template: the rows wrapper (cover classes/style with the type-cover override)
// is emitted only when there are items, one site_row per item, and the shared
// list_footer is always emitted. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	usePaging := p.Paging

	typeID := resolveTypeID(p.Type, cfg.Context.CurTypeID)

	// type-cover override.
	coverProps := p
	if typeID > 0 && cfg.Resolvers != nil && cfg.Resolvers.TypeCover != nil {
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

	var coverCls, coverStyle string
	if cfg.Resolvers != nil {
		if cfg.Resolvers.CoverClasses != nil {
			coverCls = cfg.Resolvers.CoverClasses(coverProps)
		}
		if cfg.Resolvers.CoverStyle != nil {
			coverStyle = cfg.Resolvers.CoverStyle(coverProps)
		}
	}

	if len(cfg.Items) > 0 {
		if err := tmpl.Execute(w, view{CoverCls: coverCls, CoverStyle: coverStyle, Cards: renderCards(cfg.Resolvers, cfg.Items)}); err != nil {
			return err
		}
	}

	emptyPreset, emptyTitle, emptyTitleLang := "", "暂无内容", "string_empty_default"
	if usePaging {
		emptyPreset, emptyTitle, emptyTitleLang = "filter", "暂无符合条件的网址", "website_empty_filter"
	}
	if cfg.Resolvers != nil && cfg.Resolvers.Footer != nil {
		return cfg.Resolvers.Footer(w, len(cfg.Items) > 0, usePaging, emptyPreset, emptyTitle, emptyTitleLang)
	}
	return nil
}

// renderCards renders one card per item through the shared site_row partial.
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
