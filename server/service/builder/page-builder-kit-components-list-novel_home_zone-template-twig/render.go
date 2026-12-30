package novelhomezone

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// groupView is one rendered group body.
type groupView struct {
	TypeID int
	Mode   string // "text" | "cover"
	Body   template.HTML
}

// view is the template data model.
type view struct {
	SecHead template.HTML
	Groups  []groupView
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// SecHead renders the shared sec_head partial (title + icon + 更多).
	SecHead func(w io.Writer, title, lang, moreURL string) error
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *TypeCover
	// CoverClasses mirrors pb_cover_classes for the cover group.
	CoverClasses func(card, ratio string) string
	// CoverStyle mirrors pb_cover_style for the cover group.
	CoverStyle func(card, ratio string) string
	// Card renders the shared art_book_card partial for one item.
	Card func(w io.Writer, item Item) error
	// TextCols renders the shared novel_home_zone_text_cols partial.
	TextCols func(w io.Writer, items []Item, colNum int) error
}

// Config is the full render input for novel_home_zone.
type Config struct {
	Props     Props      `json:"props"`
	Groups    []Group    `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the novel_home_zone template into w for cfg. It mirrors the
// v11 template: the sec_head and the per-category group bodies (text cols or
// cover grid) are emitted only when there are groups. It performs no I/O beyond
// writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	if len(cfg.Groups) == 0 {
		return nil
	}

	secHead := renderSecHead(cfg.Resolvers, p)

	groups := make([]groupView, 0, len(cfg.Groups))
	for _, g := range cfg.Groups {
		body := renderGroup(cfg.Resolvers, p, g)
		if body == "" {
			continue
		}
		groups = append(groups, groupView{TypeID: g.TypeID, Mode: g.Mode, Body: body})
	}

	return tmpl.Execute(w, view{SecHead: secHead, Groups: groups})
}

func renderSecHead(r *Resolvers, p Props) template.HTML {
	if r == nil || r.SecHead == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.SecHead(&buf, p.Title, p.TitleKey, p.MoreURL); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderGroup(r *Resolvers, p Props, g Group) template.HTML {
	if g.Mode == ModeText {
		return renderTextCols(r, g.Items, p.ColNum)
	}
	return renderCoverGrid(r, g)
}

func renderTextCols(r *Resolvers, items []Item, colNum int) template.HTML {
	if r == nil || r.TextCols == nil || len(items) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := r.TextCols(&buf, items, colNum); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderCoverGrid(r *Resolvers, g Group) template.HTML {
	if len(g.Items) == 0 || r == nil || r.Card == nil {
		return ""
	}
	card, ratio := "poster-v", "3-4"
	if r.TypeCover != nil {
		if tc := r.TypeCover(g.TypeID); tc != nil {
			if tc.Orient == "h" {
				card = "poster-h"
			}
			if tc.Ratio != "" {
				ratio = tc.Ratio
			}
		}
	}
	cls := ""
	if r.CoverClasses != nil {
		cls = r.CoverClasses(card, ratio)
	}
	style := ""
	if r.CoverStyle != nil {
		style = r.CoverStyle(card, ratio)
	}

	var cards bytes.Buffer
	for _, it := range g.Items {
		if err := r.Card(&cards, it); err != nil {
			return ""
		}
	}

	attrs := ""
	if style != "" {
		attrs = ` style="` + style + `"`
	}
	return template.HTML(`<div class="bili-grid pb-art-list nv-zone-grid ` + cls + `"` + attrs + `>` + cards.String() + `</div>`)
}
