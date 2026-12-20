package actorlist

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the actor_list template. The grid shell's class list and cover style
// are derived from fixed tokens (pb_cover_classes / pb_cover_style), so no
// user-controlled value is emitted into the markup by this package. The only
// values emitted verbatim are the already-escaped actor-card HTML
// (Resolvers.Card), the already-escaped paging HTML (Resolvers.Paging) and the
// already-escaped empty-state HTML (Resolvers.Empty).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Item is one already-fetched actor row (mac_actor(...).list element) passed
// opaquely to the card renderer. The component never reads row fields — the
// shared actor_card component does — so the concrete row type is owned by that
// card component and passed through here as-is.
type Item = any

// CardRenderer renders one actor card via the shared actor_card partial
// (page-builder-kit/shared/actor_card.twig in v11). It must write
// already-escaped HTML; actor_list injects the result verbatim inside the grid.
type CardRenderer func(w io.Writer, item Item) error

// EmptyProps are the resolved empty-state props the template passes to the
// shared list_footer partial (which forwards them to
// page-builder-components/empty_state/template.twig).
type EmptyProps struct {
	// Preset is the empty_state preset ("" when paging off, "filter" on).
	Preset string
	// Title is the empty_state title text.
	Title string
	// TitleLang is the empty_state i18n key.
	TitleLang string
}

// EmptyRenderer renders the shared empty_state partial with the computed props.
// It must write already-escaped HTML.
type EmptyRenderer func(w io.Writer, p EmptyProps) error

// PagingRenderer renders the shared paging partial (v11
// page-builder-components/paging/template.twig) with the already-resolved
// mac_paging result. It must write already-escaped HTML.
type PagingRenderer func(w io.Writer) error

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers and the shared partials). A nil Resolvers (or a nil field)
// means "shared data unavailable", in which case the component degrades
// exactly as the v11 template does with empty data: no cover override, no card
// content, no footer content.
type Resolvers struct {
	// Cover resolves a category's cover (v11 mac_type_cover). nil = use the
	// card/ratio props.
	Cover CoverResolver
	// Card renders one actor card (v11 shared actor_card.twig). nil = render
	// empty grid items.
	Card CardRenderer
	// Empty renders the empty_state partial (v11 list_footer -> empty_state).
	// nil = render no footer content.
	Empty EmptyRenderer
	// Paging renders the paging partial (v11 list_footer -> paging). nil =
	// render no footer content.
	Paging PagingRenderer
}

// Config is the full render input for actor_list: the designer props, the
// current category/paging context, the already-fetched actor rows and the
// shared resolvers.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, an empty
// context, no items and no resolvers.
func DefaultConfig() Config {
	return Config{
		Props:   DefaultProps(),
		Context: Context{},
	}
}

// view is the template data model.
type view struct {
	HasItems     bool
	CoverClasses string
	CoverStyle   template.CSS
	Cards        []template.HTML
	Footer       template.HTML
}

// Render executes the actor_list template into w for cfg. It mirrors the v11
// template: the props default chain is applied, the category cover override is
// resolved, the grid renders only for a non-empty item list with each card
// injected verbatim, and the footer renders the paging partial (paging on +
// non-empty list) or the empty-state partial (empty list). It performs no I/O
// beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg.Props = cfg.Props.Normalize()
	return tmpl.Execute(w, buildView(cfg))
}

func buildView(cfg Config) view {
	p := cfg.Props

	typeID := p.typeID(cfg.Context.TypeID)
	var cover *TypeCover
	if cfg.Resolvers != nil && cfg.Resolvers.Cover != nil && typeID > 0 {
		cover = cfg.Resolvers.Cover(typeID)
	}
	cp := p.coverPropsOf(cover)

	v := view{
		CoverClasses: coverClasses(cp),
		CoverStyle:   template.CSS(coverStyle(cp)),
	}

	if len(cfg.Items) == 0 {
		v.Footer = renderEmpty(cfg.Resolvers, emptyPropsFor(p))
		return v
	}

	v.HasItems = true
	v.Cards = make([]template.HTML, 0, len(cfg.Items))
	for _, it := range cfg.Items {
		v.Cards = append(v.Cards, renderCard(cfg.Resolvers, it))
	}
	if p.Paging {
		v.Footer = renderPaging(cfg.Resolvers)
	}
	return v
}

// emptyPropsFor mirrors the template's list_footer props: paging on uses the
// filter empty state, paging off uses the default empty state.
func emptyPropsFor(p Props) EmptyProps {
	if p.Paging {
		return EmptyProps{Preset: "filter", Title: "暂无符合条件的演员", TitleLang: "actor_empty_filter"}
	}
	return EmptyProps{Preset: "", Title: "暂无演员", TitleLang: "actor_empty_default"}
}

func renderCard(r *Resolvers, item Item) template.HTML {
	if r == nil || r.Card == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Card(&buf, item); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderEmpty(r *Resolvers, p EmptyProps) template.HTML {
	if r == nil || r.Empty == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Empty(&buf, p); err != nil {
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
