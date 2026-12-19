// Package role renders the lulu (噜噜视频) theme role list page
// (v11 theme/lulu/html/role/index.twig) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed list-page model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 role/index.twig (+ _generic/list.twig +
// widget/content_card.twig + widget/browse_pager.twig + layout/base.twig
// document-shell essentials): the document title and SEO metadata, the page
// title bar, the role-card grid and the pager are fully server-rendered. The
// theme's htmx boosting, infinite-scroll and pager-jump hooks are progressive
// enhancement and are intentionally absent here so the first screen stays
// readable and navigable without JavaScript.
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise the
// href is derived from id via url_play(id,1,1) (the default url_rule
// /play/{id}/1/1.html), and only a card with neither URL nor id falls back to
// "#". This is the shared content_card fallback: the role list item carries no
// pre-resolved url and no type_id, and the lulu content_card has no role
// branch, so v11's lulu role card links fall back to url_play — reproduced
// here verbatim per B02 (the default theme routes role cards through
// url_role(id); the lulu list does not). Because this slice cannot reach the
// server-side url_rule engine, the fallback uses the v11 factory-default play
// rule; when a site overrides url_rule the internal page API must pre-resolve
// Card.URL (the fallback only applies when URL is empty) — the real role URL
// is url_role(id), the factory default /role/{id}.html.
//
// The role list item (RolePublicService::formatListItem) carries name, pic and
// remarks but no sub/blurb/year/area, so the v11 content_card renders the name
// as the title and the remarks badge, with no secondary line (the default
// theme shows actor_name as a sub line; the lulu content_card does not read
// actor_name).
//
// v11 route: GET /role and GET /:lang/role -> Role::index
// (app/web/route/route.php:161-162, app/web/controller/Role.php:119,
// docs/contracts/theme-data.md「角色列表页」).
package role

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_role (zh-Hans) "角色".
	defaultPageTitle = "角色"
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
// poster-1.svg') resolved against the built-in lulu pack). The role list
// never sets card_module, so it always uses the vod poster placeholder.
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu role list page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the card items and the pagination are produced by the internal
// page API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocumentTitle falls back to
	// "{PageTitle} - {SiteName}" (v11 list.twig title block: seos.role_name
	// when set, else "{page_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seos.role_des, falling
	// back to the site description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seos.role_key, falling back to
	// the site keywords).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /role or
	// /{lang}/role + optional query string).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates; the role
	// list page lists every enabled language).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the page title-bar and <h1> text (v11 page_title =
	// T.t('pt_role', lang) = "角色" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Items are the role cards rendered in the grid (v11 items).
	Items []Card `json:"items,omitempty"`

	// Pagination drives the server-rendered pager (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the grid or the empty state
	// (v11 surfaces a failed role list query as an HTTP error; this slice
	// renders the failure in-band so the first screen stays readable). The
	// list query's 422/404 rejections are still answered by the resolver with
	// the corresponding HTTP status, not this field.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Card is one role card in the grid (v11 widget/content_card.twig consuming a
// role list item). It mirrors the fields content_card.twig reads for the role
// list view. The role list item carries no type_id, no card_module and no
// sub/blurb/year/area, so there is no art/manga/series branch and no secondary
// line; the poster is Pic (the role list item has no pic_thumb).
type Card struct {
	// ID is the role id (v11 it.id), used for the link fallback.
	ID int64 `json:"id,omitempty"`
	// Name is the card title (v11 it.name).
	Name string `json:"name"`
	// NameFallback is the translated fallback title (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); the role list item has no
	// url, so this is normally empty and the fallback applies. The internal
	// page API should pre-resolve url_role(id) here.
	URL string `json:"url,omitempty"`
	// Pic is the role photo (v11 it.pic); the role list item has no pic_thumb,
	// so this is the only poster source.
	Pic string `json:"pic,omitempty"`
	// Remarks is the corner badge (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
}

// Pagination is the server-rendered pager state (v11 pagination). Page and
// TotalPages drive the pager; PerPage/Total are carried through for the wire
// contract. The lulu role list page renders the browse_pager non-template
// branch (no page_url/prefix), so pager links are plain "?page=N".
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// DocumentTitle returns the document <title> (v11 list.twig title block):
// Title when set (seos.role_name), otherwise "{PageTitle} - {SiteName}",
// otherwise PageTitle alone (PageTitle defaults to "角色" when empty).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitle
	if pt == "" {
		pt = defaultPageTitle
	}
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// CardHref resolves the card link following v11 content_card.twig: the
// explicit URL when set, otherwise url_play(id,1,1) (the default url_rule
// /play/{id}/1/1.html), otherwise "#". A role card has no type_id, so there
// is no /series branch.
func (c Card) CardHref() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID != 0 {
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

// Title returns the resolved card title: Name, else NameFallback (v11
// _name = name|name_fallback).
func (c Card) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return c.NameFallback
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

// PosterPlaceholder returns the placeholder poster asset URL rendered when a
// card has no usable poster (v11 content_card.twig placeholder image).
func (Page) PosterPlaceholder() string {
	return PlaceholderPoster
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

// Render executes the lulu role list page template into w. Defaults are
// applied to a local copy (language, page title, empty text and page number)
// so the embedded template can read fields directly without mutating the
// caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	if p.Pagination.Page < 1 {
		p.Pagination.Page = defaultPageNum
	}
	return indexTmpl.Execute(w, p)
}
