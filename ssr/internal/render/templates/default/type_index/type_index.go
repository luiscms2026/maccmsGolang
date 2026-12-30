// Package typeindex renders the default theme type index (分类页) page as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed category
// page model, the embedded html/template and the render entrypoint. It is not
// yet wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme/page — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/type/index.twig + widget/vod_box.twig +
// widget/type_art.twig + widget/art_box.twig + widget/type_paging.twig): the
// first screen — document title, SEO keywords/description, the category name,
// the item grid (vod posters for mid != 2, article rows for mid == 2), the
// empty placeholder and the pager — is fully server-rendered. The v11 filter
// drawer, tag wall, sort highlighting and lazy-loading scripts are progressive
// enhancement and are intentionally absent here so the first screen stays
// readable and navigable without JavaScript.
package typeindex

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed type_index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "type_index.html"))

// Page is the typed model for the default theme type index first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name shown in the header brand (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 type.seo_title ?: type.name - site.name,
	// or the theme arti_name override when mid == 2). Resolved by the server.
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 type.seo_des / arti_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 type.seo_key / arti_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Type is the category being listed (v11 type).
	Type TypeInfo `json:"type"`
	// Items is the first-screen content list (vod boxes for mid != 2, article
	// rows for mid == 2).
	Items []Item `json:"items,omitempty"`
	// Pager is the category pagination (v11 pagination).
	Pager Pager `json:"pager,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeInfo is the category identity and its content module id (v11 type).
type TypeInfo struct {
	// ID is the category id.
	ID int64 `json:"id"`
	// Mid is the content module id: 1 = vod, 2 = art, 12 = manga, 8 = actor,
	// others = website (v11 type.mid). It selects the item rendering branch.
	Mid int `json:"mid"`
	// Name is the category display name.
	Name string `json:"name"`
	// En is the category url alias (v11 type.en), used to build the page base.
	En string `json:"en,omitempty"`
}

// IsArt reports whether the category lists articles (mid == 2).
func (t TypeInfo) IsArt() bool { return t.Mid == 2 }

// Item is one entry in the type index list. It reuses page.Item (Title/URL)
// for the shared first-screen title + link semantics and adds the v11
// vod_box/art_box display fields.
type Item struct {
	page.Item
	// Remarks is the poster status badge text (vod pic_text) or the article
	// status (art_box remarks).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the vod subtitle (vod_box sub).
	Sub string `json:"sub,omitempty"`
	// Thumb is the poster / cover image URL (vod pic_thumb, art pic). Rendered
	// server-side via a plain <img loading="lazy"> so images need no JavaScript.
	Thumb string `json:"thumb,omitempty"`
	// Blurb is the article summary (art_box blurb).
	Blurb string `json:"blurb,omitempty"`
	// Author is the article author (art_box author).
	Author string `json:"author,omitempty"`
	// Hits is the article read count (art_box hits).
	Hits int64 `json:"hits,omitempty"`
	// UpdatedAt is the pre-formatted article update time (v11 friendly_date_i18n).
	UpdatedAt string `json:"updated_at,omitempty"`
}

// Pager is the category pagination (v11 pagination).
type Pager struct {
	// Page is the current page (1-based).
	Page int `json:"page"`
	// TotalPages is the total number of pages.
	TotalPages int `json:"total_pages"`
	// Total is the total number of entries (v11 pagination.total).
	Total int64 `json:"total"`
	// Base is the category page base path (v11 url_type({en: type.en})), e.g.
	// "/type/dianying". Page links are built as Base + "?page=N".
	Base string `json:"base,omitempty"`
}

// HasPages reports whether the pager must render (more than one page).
func (p Pager) HasPages() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	if p.Page > 1 {
		return p.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pager) NextPage() int {
	if p.Page < p.TotalPages {
		return p.Page + 1
	}
	return p.TotalPages
}

// Pages returns the page-number window around the current page (v11
// first = max(1, cur-2), last = min(total, cur+2)).
func (p Pager) Pages() []int {
	first := p.Page - 2
	if first < 1 {
		first = 1
	}
	last := p.Page + 2
	if last > p.TotalPages {
		last = p.TotalPages
	}
	if last < first {
		last = first
	}
	out := make([]int, 0, last-first+1)
	for i := first; i <= last; i++ {
		out = append(out, i)
	}
	return out
}

// ShowFirstGap reports whether an ellipsis precedes the page window (v11
// _cur > 3 and _first > 1).
func (p Pager) ShowFirstGap() bool { return p.Page > 3 }

// ShowLastGap reports whether an ellipsis follows the page window (v11
// _last < _total).
func (p Pager) ShowLastGap() bool { return p.Page+2 < p.TotalPages }

// TotalUnit returns the v11 total-count unit text for the category mid.
func (p Page) TotalUnit() string {
	switch {
	case p.Type.IsArt():
		return " 篇"
	case p.Type.Mid == 6 || p.Type.Mid == 12:
		return " 部漫画"
	case p.Type.Mid == 8:
		return " 个明星"
	default:
		return " 个影片"
	}
}

// Render executes the type index template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
