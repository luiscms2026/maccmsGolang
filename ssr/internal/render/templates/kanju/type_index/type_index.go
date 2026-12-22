// Package type_index renders the kanju theme type (category) index page as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed type-index
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/kanju/html/type/index.twig + widget/content_card.twig
// + widget/i18n.twig): the first screen — the type name in the page bar and
// <h1>, the child category chips, the movie year filter, the content grid and
// the pager — is fully server-rendered. The theme's infinite-scroll and
// htmx/fragment scripts are progressive enhancement and are intentionally
// absent here so the first screen stays readable without JavaScript; the movie
// infinite-scroll hook survives only as the data-k-infinite attributes that
// the progressive-enhancement script would read, not as executable code.
package type_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"time"
)

//go:embed type_index.html
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "type_index.html"))

// yearFunc returns the current calendar year used to derive the movie year
// filter chips. It is a variable (not a const) so tests can pin it and assert
// the derived window deterministically without depending on the wall clock.
var yearFunc = func() int { return time.Now().Year() }

// MovieYearWindow is the number of descending year chips v11 renders for a
// movie type: `range("now"|date("Y"), "now"|date("Y") - 9)` yields the current
// year and the 9 preceding years (10 chips total).
const MovieYearWindow = 10

// TypeIndexPage is the typed model for the kanju theme type index first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
type TypeIndexPage struct {
	// SiteName is the site name appended after the type name in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// TypeName is the category display name (_type.name); rendered in the
	// page bar title and the <h1>. Empty falls back to "分类" (v11
	// T.t('pt_type', lang)).
	TypeName string `json:"type_name"`
	// Title is an explicit document <title>. When empty, DocumentTitle falls
	// back to "{DisplayName} - {SiteName}" (the v11 title_template_type shape).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta, resolved from the type
	// seo_key and the site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Mid is the content module id of the type. Mid == 1 (movie) enables the
	// year filter chips and the infinite-scroll mode.
	Mid int `json:"mid,omitempty"`
	// BaseURL is the type's own URL (url_type when en is set, else "/type").
	// The "全部" chips link here; the movie year chips append ?year=.
	BaseURL string `json:"base_url,omitempty"`
	// Children are the child category chips; at most 16 are rendered (v11
	// `_kids|slice(0, 16)` — the API is expected to resolve each child's URL).
	Children []Category `json:"children,omitempty"`
	// Years is an optional override for the movie year chips. For Mid == 1 it
	// is used verbatim when non-empty, otherwise YearChips derives the v11
	// window from the current year. For any other Mid it is ignored.
	Years []int `json:"years,omitempty"`
	// Items are the first-screen content cards (v11 `_items`).
	Items []Card `json:"items,omitempty"`
	// Page is the current page number (1-based, v11 `_pg.page`).
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 `_pg.total_pages`).
	TotalPages int `json:"total_pages,omitempty"`
	// PerPage is the page size echoed into the infinite-scroll hook; empty
	// resolves to 20 (the v11 per_page default).
	PerPage int `json:"per_page,omitempty"`
	// EmptyText is the empty-state placeholder; empty defaults to "暂无内容"
	// (v11 `empty_text|default('暂无内容')`).
	EmptyText string `json:"empty_text,omitempty"`
}

// Category is one child category chip (v11 `_kids` entries).
// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Category struct {
	// Name is the child category display name (v11 `c.name`).
	Name string `json:"name"`
	// ID is the child category id used for the v11 `?tid=` fallback link when
	// URL is empty (v11 `c.id`).
	ID int64 `json:"id,omitempty"`
	// URL is the resolved child category link (v11 `url_type({en: c.en})`).
	URL string `json:"url,omitempty"`
}

// Card is one content-grid card (v11 `_items` entries). It carries the id
// alongside the resolved link so the template can reproduce v11
// content_card.twig's defensive fallback for an empty URL. It is a package
// type rather than the shared page.Item because page.Item (title/url) cannot
// express the id required by that fallback.
type Card struct {
	// Name is the card title (v11 `it.name`, falling back to name_fallback).
	Name string `json:"name"`
	// URL is the authoritative, API-resolved link (v11 `it.url`).
	URL string `json:"url,omitempty"`
	// ID is the content id used by the url_play fallback (v11 `it.id`).
	ID int64 `json:"id,omitempty"`
}

// DisplayName returns the type display name, falling back to "分类" (v11
// T.t('pt_type', lang)) when TypeName is empty.
func (p TypeIndexPage) DisplayName() string {
	if p.TypeName != "" {
		return p.TypeName
	}
	return "分类"
}

// DocumentTitle returns the document <title>, falling back to the v11
// `{{ _title }} - {{ site.name }}` shape (with _title itself falling back to
// "分类") and finally to the bare display name.
func (p TypeIndexPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.DisplayName()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// Base returns the type's base URL, defaulting to "/type" (v11 `_base`).
func (p TypeIndexPage) Base() string {
	if p.BaseURL != "" {
		return p.BaseURL
	}
	return "/type"
}

// MaxChildren is the v11 `_kids|slice(0, 16)` cap on rendered child chips.
const MaxChildren = 16

// VisibleChildren returns at most MaxChildren child chips (v11
// `_kids|slice(0, 16)`). The API may carry more children; the template never
// renders beyond this cap.
func (p TypeIndexPage) VisibleChildren() []Category {
	if len(p.Children) <= MaxChildren {
		return p.Children
	}
	return p.Children[:MaxChildren]
}

// ChildHref resolves a child category chip link the way v11 type/index.twig
// does: the resolved URL when present, otherwise the base URL with a `?tid=`
// filter (v11 `_base?tid={{c.id|default(0)}}`).
func (p TypeIndexPage) ChildHref(c Category) string {
	if c.URL != "" {
		return c.URL
	}
	return fmt.Sprintf("%s?tid=%d", p.Base(), c.ID)
}

// CardHref resolves a card link the way v11 content_card.twig does for the
// type index page. That page includes the card with `{it: it}` only, so
// card_module is empty and the art/manga branches never fire; the effective
// chain is:
//
//   - it.url when present (the authoritative, API-resolved link);
//   - else url_play(id, 1, 1) — the v11 default play url_rule — when id > 0;
//   - else "#".
func (p TypeIndexPage) CardHref(c Card) string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

// YearChips returns the year filter chips rendered by the template. v11
// computes `_years = _mid == 1 ? range(nowY, nowY-9) : []` — a fixed
// descending 10-year window, only for movie types. The wire Years slice is an
// override used when the caller supplies deterministic chips; for any Mid other
// than 1 it is ignored entirely, matching the v11 `_mid == 1` gate.
func (p TypeIndexPage) YearChips() []int {
	if p.Mid != 1 {
		return nil
	}
	if len(p.Years) > 0 {
		return p.Years
	}
	nowY := yearFunc()
	ys := make([]int, 0, MovieYearWindow)
	for y := nowY; y >= nowY-MovieYearWindow+1; y-- {
		ys = append(ys, y)
	}
	return ys
}

// Infinite reports whether the movie infinite-scroll mode is active
// (v11 `_inf_on = _mid == 1 and _pg.total_pages > 1`).
func (p TypeIndexPage) Infinite() bool {
	return p.Mid == 1 && p.TotalPages > 1
}

// PageValue returns the current page number, defaulting to 1 (v11
// `_pg.page|default(1)`).
func (p TypeIndexPage) PageValue() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PrevPage returns the previous page number, clamped to >= 1.
func (p TypeIndexPage) PrevPage() int {
	if p.PageValue() <= 1 {
		return 1
	}
	return p.PageValue() - 1
}

// NextPage returns the next page number, clamped to <= TotalPages.
func (p TypeIndexPage) NextPage() int {
	pg := p.PageValue()
	if p.TotalPages <= 0 || pg >= p.TotalPages {
		return pg
	}
	return pg + 1
}

// PerPageValue returns the per-page value, defaulting to 20.
func (p TypeIndexPage) PerPageValue() int {
	if p.PerPage <= 0 {
		return 20
	}
	return p.PerPage
}

// EmptyPlaceholder returns the empty-state text, defaulting to "暂无内容".
func (p TypeIndexPage) EmptyPlaceholder() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return "暂无内容"
}

// Render executes the kanju type index template into w.
func Render(w io.Writer, p TypeIndexPage) error {
	return tmpl.Execute(w, p)
}
