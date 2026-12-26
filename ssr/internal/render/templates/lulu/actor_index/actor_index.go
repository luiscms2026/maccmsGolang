// Package actor_index renders the lulu (噜噜视频) theme actor list page
// (v11 theme/lulu/html/actor/index.twig) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed list-page model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 actor/index.twig (+ _generic/list.twig +
// widget/content_card.twig + widget/browse_pager.twig + layout/base.twig
// document-shell essentials): the document title and SEO metadata, the page
// title bar, the poster-card grid and the pager are fully server-rendered. The
// theme's htmx boosting, infinite-scroll and pager-jump hooks are progressive
// enhancement and are intentionally absent here so the first screen stays
// readable and navigable without JavaScript.
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise the
// href is derived from id + type_id (a series-type vod links to /series/:id,
// any other entry links to url_play(id,1,1), i.e. the default url_rule
// /play/{id}/1/1.html), and only a card with neither URL nor id falls back to
// "#". This is the shared content_card fallback: the actor list item
// (PublicActorListItem) carries no pre-resolved url, so v11's lulu actor card
// links fall back to url_play — reproduced here verbatim per B02 (the default
// theme routes actor cards through url_actor; the lulu list does not). Because
// this slice cannot reach the server-side url_rule engine, the fallback uses
// the v11 factory-default play rule; when a site overrides url_rule the
// internal page API must pre-resolve Card.URL (the fallback only applies when
// URL is empty).
//
// v11 route: GET /actor and GET /:lang/actor -> Actor::index
// (app/web/route/route.php:158-159).
package actor_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(i18n.New("index.html", "lulu").ParseFS(indexFS, "index.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_actor (zh-Hans) "演员".
	defaultPageTitle = "演员"
	// defaultEmptyText is v11 _generic/list.twig empty_text default.
	defaultEmptyText = "暂无内容"
	// defaultPageNum is the v11 pagination page floor.
	defaultPageNum = 1
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The content_card
	// no-pic placeholder image lives under this prefix; the page API should
	// emit the same server-resolved path, this constant is the built-in
	// fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when a card has
// no usable poster image (v11 content_card.twig asset('images/placeholder/
// poster-1.svg') resolved against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu actor list page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the card items and the pagination are produced by the internal
// page API before rendering (the SSR process never talks to business storage).
type Page struct {
	Routing *i18n.Routing `json:"-"`
	// SiteName is the brand/site name used when composing the <title>
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocumentTitle falls back to
	// "{PageTitle} - {SiteName}" (v11 list.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates; the actor
	// list page lists every enabled language).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the page title-bar and <h1> text (v11 page_title =
	// T.t('pt_actor', lang) = "演员" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of
	// vod type ids whose cards link to /series/:id instead of /play/:id/1/1.
	// The internal page API resolves this from LuluThemeConfig; empty means no
	// type is treated as a series type.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Items are the actor poster cards rendered in the grid (v11 items).
	Items []Card `json:"items,omitempty"`

	// Pagination drives the server-rendered pager (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Card is one actor poster card in the grid (v11 widget/content_card.twig
// consuming a PublicActorListItem). It mirrors the fields content_card.twig
// reads for the list view; the actor list item has no pic_thumb/sub/year, so
// the poster is Pic and the secondary line is Blurb (fallback Area).
type Card struct {
	// ID is the actor id (v11 it.id), used for the link fallback.
	ID int64 `json:"id,omitempty"`
	// TypeID is the actor type id (v11 it.type_id), used by the series-link
	// branch of content_card.twig.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the card title (v11 it.name).
	Name string `json:"name"`
	// NameFallback is the translated fallback title (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); the actor list item has no
	// url, so this is normally empty and the fallback applies.
	URL string `json:"url,omitempty"`
	// Pic is the actor photo (v11 it.pic); the actor list item has no
	// pic_thumb, so this is the only poster source.
	Pic string `json:"pic,omitempty"`
	// Blurb is the secondary line (v11 it.blurb, the actor's blurb/description
	// snippet). content_card.twig reads it.sub|default(it.blurb); the actor
	// list item has no sub, so Blurb is the meta line, falling back to Area.
	Blurb string `json:"blurb,omitempty"`
	// Remarks is the corner badge (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Area is the region (v11 it.area), used as the meta fallback when Blurb
	// is empty or equals the title (the actor list item has no year).
	Area string `json:"area,omitempty"`
}

// Pagination is the server-rendered pager state (v11 pagination). Page and
// TotalPages drive the pager; PerPage/Total are carried through for the wire
// contract. The lulu actor list page renders the browse_pager non-template
// branch (no page_url/prefix), so pager links are plain "?page=N".
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// DocumentTitle returns the document <title> (v11 list.twig title block):
// Title + " - " + SiteName when Title is set, otherwise PageTitle + " - " +
// SiteName (PageTitle defaults to "演员" when empty), otherwise SiteName.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		if p.SiteName != "" {
			return p.Title + " - " + p.SiteName
		}
		return p.Title
	}
	pt := p.PageTitle
	if pt == "" {
		pt = i18n.T("lulu", "pt_actor", p.Lang, defaultPageTitle)
	}
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// HomeHref returns the back/home link target, language-prefixed for a
// non-default language (v11 LangPrefixedLinks: /en/... stays on /en/).
func (p Page) HomeHref() string {
	if prefix := p.Routing.Prefix(p.Lang); prefix != "" {
		return prefix
	}
	return "/"
}

// CardHref resolves the card link following v11 content_card.twig: a series
// type links /series/{id}, otherwise the server-resolved play URL, otherwise
// /play/{id}/1/1.html, otherwise "#".
func (p Page) CardHref(c Card) string {
	if c.ID != 0 && p.isSeriesType(c.TypeID) {
		return fmt.Sprintf("/series/%d", c.ID)
	}
	if c.URL != "" {
		return c.URL
	}
	if c.ID != 0 {
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

func (p Page) isSeriesType(typeID int64) bool {
	if typeID == 0 {
		return false
	}
	for _, id := range p.SeriesTypeIDs {
		if id == typeID {
			return true
		}
	}
	return false
}

// PosterPlaceholder returns the placeholder poster asset URL rendered when a
// card has no usable poster (v11 content_card.twig placeholder image).
func (Page) PosterPlaceholder() string {
	return PlaceholderPoster
}

// Title returns the resolved card title: Name, else NameFallback (v11
// _name = name|name_fallback).
func (c Card) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return c.NameFallback
}

// Meta returns the resolved secondary line (v11 content_card.twig _sub):
// Blurb when present and distinct from the title, else Area (the actor list
// item has no sub/year, so this is the blurb → area fallback chain).
func (c Card) Meta() string {
	name := c.Title()
	if c.Blurb != "" && c.Blurb != name {
		return c.Blurb
	}
	if c.Area != "" {
		return c.Area
	}
	return ""
}

// Poster returns the resolved poster image URL (v11 _pic = pic, trimmed); an
// empty or "no picture" placeholder marker resolves to "", which renders the
// placeholder poster instead.
func (c Card) Poster() string {
	pic := strings.TrimSpace(c.Pic)
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// isNoPic mirrors v11 content_card.twig `_is_nopic`: an empty picture, a
// "[db:..." marker, or a file named nopic/no_pic (optionally suffixed) is
// treated as "no picture" and renders the placeholder.
func isNoPic(pic string) bool {
	if pic == "" {
		return true
	}
	lower := strings.ToLower(pic)
	if strings.Contains(lower, "[db:") {
		return true
	}
	name := strings.ReplaceAll(lower, "\\", "/")
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base == "nopic" || base == "no_pic" ||
		strings.HasPrefix(base, "nopic.") || strings.HasPrefix(base, "no_pic.")
}

// normalize clamps the pager to a valid [1,total] range (v11 browse_pager.twig
// clamps page and total the same way).
func (p Pagination) normalize() Pagination {
	total := p.TotalPages
	if total < 1 {
		total = 1
	}
	cur := p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return Pagination{Page: cur, PerPage: p.PerPage, Total: p.Total, TotalPages: total}
}

// HasPager reports whether the pager should render (v11 browse_pager renders
// only when total_pages > 1).
func (p Pagination) HasPager() bool { return p.normalize().TotalPages > 1 }

// HasPrev reports whether a previous page link must be rendered.
func (p Pagination) HasPrev() bool { return p.normalize().Page > 1 }

// HasNext reports whether a next page link must be rendered.
func (p Pagination) HasNext() bool { n := p.normalize(); return n.Page < n.TotalPages }

// PrevHref returns the previous page href, or "" when on the first page.
func (p Pagination) PrevHref() string {
	n := p.normalize()
	if n.Page <= 1 {
		return ""
	}
	return "?page=" + strconv.Itoa(n.Page-1)
}

// NextHref returns the next page href, or "" when on the last page.
func (p Pagination) NextHref() string {
	n := p.normalize()
	if n.Page >= n.TotalPages {
		return ""
	}
	return "?page=" + strconv.Itoa(n.Page+1)
}

// CurPage returns the clamped current page.
func (p Pagination) CurPage() int { return p.normalize().Page }

// TotalPage returns the clamped total page count (v11 pagination.total_pages).
func (p Pagination) TotalPage() int { return p.normalize().TotalPages }

// PageLink is one numbered pager entry (current page has Active set).
type PageLink struct {
	Num    int
	Href   string
	Active bool
}

// PageLinks returns the windowed page-number links (up to 5), faithful to
// browse_pager.twig's non-template branch (no page_url/prefix): a window of at
// most 5 pages centered on the current page, clamped to [1,total].
func (p Pagination) PageLinks() []PageLink {
	n := p.normalize()
	if n.TotalPages <= 1 {
		return nil
	}
	from := n.Page - 2
	if from < 1 {
		from = 1
	}
	to := from + 4
	if to > n.TotalPages {
		to = n.TotalPages
	}
	from = to - 4
	if from < 1 {
		from = 1
	}
	out := make([]PageLink, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, PageLink{Num: i, Href: "?page=" + strconv.Itoa(i), Active: i == n.Page})
	}
	return out
}

// Render executes the lulu actor list page template into w. Defaults are
// applied to a local copy (language, page title, empty text and page number)
// so the embedded template can read fields directly without mutating the
// caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = i18n.T("lulu", "pt_actor", p.Lang, defaultPageTitle)
	}
	if p.EmptyText == "" {
		p.EmptyText = i18n.T("lulu", "page_empty", p.Lang, defaultEmptyText)
	}
	if p.Pagination.Page < 1 {
		p.Pagination.Page = defaultPageNum
	}
	return indexTmpl.Execute(w, p)
}
