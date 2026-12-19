package mediarelatedpanel

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Item is one already-fetched feed row (vod/art/manga entity) passed opaquely
// to the card renderer. The panel itself never reads row fields — the shared
// vod_card/manga_card/art_row components do — so the concrete row type is owned
// by those card components and passed through here as-is.
type Item = any

// CardKind selects the shared card partial to render an item (v11 include).
type CardKind string

const (
	// CardVod is the shared vod_card partial.
	CardVod CardKind = "vod_card"
	// CardManga is the shared manga_card partial.
	CardManga CardKind = "manga_card"
	// CardArt is the shared art_row partial.
	CardArt CardKind = "art_row"
)

// CardOpts are the extra values forwarded to the art_row partial (v11
// `with {a: vo, compact, text_only}`). vod_card/manga_card read only the item.
type CardOpts struct {
	// Compact mirrors art_row compact.
	Compact bool
	// TextOnly mirrors art_row text_only.
	TextOnly bool
}

// CardRenderer renders one list-item card via the matching shared partial
// (vod_card/manga_card/art_row in v11). It must write already-escaped HTML;
// media_related_panel injects the result verbatim inside the item wrapper.
type CardRenderer func(w io.Writer, kind CardKind, item Item, opts CardOpts) error

// EmptyRenderer renders the shared empty_state partial (v11
// page-builder-components/empty_state/template.twig) with the fixed
// {title:"", title_lang:"string_no_have", preset:""} props.
type EmptyRenderer func(w io.Writer) error

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers and shared partials). A nil Resolvers (or a nil field) means
// "shared data unavailable", in which case the component degrades exactly as
// the v11 template does with empty feed data: no data-lang, no card content,
// no empty-state content.
type Resolvers struct {
	// Cover resolves the subject's category cover (v11 mac_type_cover). nil =
	// use the card/ratio props.
	Cover CoverResolver
	// Card renders one list-item card. nil = render empty item wrappers.
	Card CardRenderer
	// Empty renders the empty_state partial. nil = render an empty wrapper.
	Empty EmptyRenderer
	// LangKnown reports whether the i18n key (title, title_lang) exists (v11
	// mac_i18n_key). nil = never; data-lang is only emitted for known keys.
	LangKnown func(title, lang string) bool
}

// itemView is one rendered item wrapper with its pre-rendered card content.
type itemView struct {
	Card template.HTML
}

// view is the template data model.
type view struct {
	SectionClass   string
	CoverStyle     template.CSS
	Title          string
	DataLang       string
	HasItems       bool
	ContainerClass string
	Items          []itemView
	Empty          template.HTML
}

// Render executes the media_related_panel template into w for the given props,
// subject and already-resolved items. It mirrors the v11 template: props are
// defaulted/clamped via Normalize, the section cover classes/style derive from
// the subject's category cover (or the card/ratio props), the title carries
// data-lang only for a known i18n key, the list container follows
// bind/layout/context, each item is wrapped in a pb-media-related__item and
// rendered through the card renderer matching the bound entity, and an empty
// list renders the empty-state wrapper. Every field the component owns is
// escaped contextually by html/template; the injected card/empty HTML is
// already-escaped by its own component and injected verbatim. It never performs
// I/O beyond writing to w.
func Render(w io.Writer, p Props, s Subject, items []Item, r *Resolvers) error {
	p = p.Normalize()
	v := buildView(p, s, items, r)
	return tmpl.Execute(w, v)
}

func buildView(p Props, s Subject, items []Item, r *Resolvers) view {
	var cover *TypeCover
	if r != nil && r.Cover != nil {
		cover = r.Cover(s.TypeID)
	}
	cp := p.coverPropsOf(cover)

	v := view{
		SectionClass:   sectionClass(p, coverClasses(cp)),
		CoverStyle:     template.CSS(coverStyle(cp)),
		Title:          p.Title,
		ContainerClass: containerClass(p),
	}
	if p.TitleLang != "" && langKnown(r, p.Title, p.TitleLang) {
		v.DataLang = p.TitleLang
	}

	if len(items) == 0 {
		v.Empty = renderEmpty(r)
		return v
	}

	v.HasItems = true
	kind := p.cardKind()
	opts := CardOpts{}
	if kind == CardArt {
		opts = CardOpts{Compact: p.RowCompact, TextOnly: p.TextOnly}
	}
	v.Items = make([]itemView, 0, len(items))
	for _, it := range items {
		v.Items = append(v.Items, itemView{Card: renderCard(r, kind, it, opts)})
	}
	return v
}

// sectionClass builds the section class list (v11 section class attribute),
// trimming the cover classes when empty.
func sectionClass(p Props, coverCls string) string {
	c := "media-panel media-panel--cinema pb-media-related pb-media-related--" +
		p.Context + " pb-media-related--" + p.Bind + " pb-media-related--" + p.Layout
	if coverCls != "" {
		c += " " + coverCls
	}
	return c
}

// containerClass selects the list container class (v11 bind/layout branch).
func containerClass(p Props) string {
	if p.Bind == BindArt && p.Layout == LayoutRows {
		c := "rows--art-related"
		if p.TextOnly {
			c += " rows--art-text"
		}
		return c + " pb-media-related__rows"
	}
	if p.Bind == BindManga {
		return "bili-grid bili-grid--related bili-grid--poster pb-media-related__grid"
	}
	c := "bili-grid bili-grid--related"
	if p.Context == ContextPlay {
		c += " bili-grid--play"
	}
	return c + " pb-media-related__grid"
}

// cardKind selects the shared card partial for the bound entity (v11
// bind/layout branch: art+rows -> art_row, manga -> manga_card, else vod_card).
func (p Props) cardKind() CardKind {
	if p.Bind == BindArt && p.Layout == LayoutRows {
		return CardArt
	}
	if p.Bind == BindManga {
		return CardManga
	}
	return CardVod
}

func renderCard(r *Resolvers, kind CardKind, item Item, opts CardOpts) template.HTML {
	if r == nil || r.Card == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Card(&buf, kind, item, opts); err != nil {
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

func langKnown(r *Resolvers, title, lang string) bool {
	return r != nil && r.LangKnown != nil && r.LangKnown(title, lang)
}
