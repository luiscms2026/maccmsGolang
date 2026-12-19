// Package label renders the lulu (噜噜视频) theme label/rank "热门" page
// (v11 theme/lulu/html/label/rank.twig, page-matrix row `lulu GET /label/rank →
// Label/rank`) as a server-side, JavaScript-free first screen with Alpine.js
// progressive enhancement.
//
// This package is a self-contained feature slice: it owns the typed rank-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/lulu/label/*), so the internal page API must render this page
// through this package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 label/rank.twig (+ _rank_card.twig + _rank_inserted_ad.twig +
// layout/base.twig document-shell essentials + widget/browse_pager.twig): the
// document shell (lang/viewport/referrer/theme-color/title/keywords/
// description/canonical/robots/hreflang alternates), the compact header (首页/
// 热门 + channel nav + search), the top ad carousel, the rank-card grid (with
// inserted grid ads), the pager and the footer are fully server-rendered. The
// carousel auto-rotation and indicator paging are Alpine.js progressive
// enhancement; the first screen stays readable and navigable without
// JavaScript.
//
// The lulu rank page is the server-paged branch of v11 Label::rank
// (app/web/controller/Label.php:36): the internal page API supplies items
// ordered by hits plus rank_page/rank_per_page/rank_total, so this package only
// renders a single page slice (it does not re-implement the non-server-paged
// rank_rows all/week/month fallback, which v11 no longer takes for lulu).
//
// Rank-card links follow v11 _rank_card.twig: a resolved URL wins; otherwise a
// vod with an id links to /series/{id} when its type is a series type, else to
// url_play(id,1,1) (default url_rule /play/{id}/1/1.html); a card with neither
// URL nor id falls back to "#". Because this slice cannot reach the server-side
// url_rule engine, the fallback uses the v11 factory-default play rule; when a
// site overrides url_rule the internal page API must pre-resolve Card.URL.
package label

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

//go:embed rank.html
var rankFS embed.FS

var rankTmpl = template.Must(template.ParseFS(rankFS, "rank.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n nav_hot (zh-Hans) "热门", used when
	// rank_title is empty and as the PageTitle fallback.
	defaultPageTitle = "热门"
	// defaultEmptyText is the v11 lulu rank empty-state title (暂无匹配内容).
	defaultEmptyText = "暂无匹配内容"
	// defaultEmptyHint is the v11 lulu rank empty-state hint.
	defaultEmptyHint = "可以切换分类或稍后重试"
	// defaultAdLabel is the v11 ad badge/aria-label fallback (广告).
	defaultAdLabel = "广告"
	// defaultAssetBase is the built-in lulu theme asset prefix (v11 asset()).
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when a card has
// no usable poster image (v11 _rank_card.twig asset('images/placeholder/
// poster-1.svg') resolved against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// denyWords mirrors v11 _rank_card.twig `_deny`: region/type/status tokens that
// are filtered out of card tags and never used as a card title fallback.
var denyWords = map[string]bool{
	"西班牙": true, "美国": true, "荷兰": true, "日本": true, "中国大陆": true,
	"中国": true, "大陆": true, "英国": true, "意大利": true, "法国": true,
	"韩国": true, "德国": true, "泰国": true, "印度": true, "俄罗斯": true,
	"香港": true, "台湾": true, "预览": true, "电影片": true, "电影": true,
	"连续剧": true, "综艺": true, "动漫": true, "短剧": true, "纪录片": true,
	"HD": true, "TS": true, "CAM": true, "完结": true,
}

// tagSeparators replaces the v11 _rank_card.twig tag separators with spaces so
// the class/tag string splits into individual tokens.
var tagSeparators = strings.NewReplacer(
	",", " ", "，", " ", "/", " ", "|", " ", "、", " ", ";", " ", "；", " ",
)

// Page is the typed model for the lulu rank page first screen. Every field that
// reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the channel nav, the rank cards (with type labels attached),
// the pagination and the ad slots are produced by the internal page API before
// rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used when composing the <title> and the
	// footer identity (v11 lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocumentTitle falls back to
	// "{PageTitle} - {SiteName}" (v11 rank.twig title block).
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
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the page title-bar/nav label and <title> fallback
	// (v11 rank_title fallback T.t('nav_hot') = "热门").
	PageTitle string `json:"page_title,omitempty"`

	// Channels are the resolved header channel entries (v11 lulu_vod_chans).
	// The rank page renders 首页/热门 statically and then these entries.
	Channels []NavItem `json:"channels,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of vod
	// type ids whose cards link to /series/:id instead of /play/:id/1/1.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Items are the rank cards (v11 items, ordered by hits and sliced to the
	// current page by the internal page API). An empty slice renders the empty
	// state.
	Items []Card `json:"items,omitempty"`

	// Pagination drives the server-rendered pager (v11 rank_page/rank_per_page/
	// rank_total, browse_pager.twig non-template branch → "?page=N").
	Pagination Pagination `json:"pagination,omitempty"`

	// TopSlides are the top carousel ad slides (v11 banner1 ad slot). When
	// non-empty the carousel renders; the v11 hardcoded demo carousel (external
	// CDN images) is intentionally not reproduced because it references real
	// third-party assets — the page API supplies real slides instead.
	TopSlides []Slide `json:"top_slides,omitempty"`

	// InsertAds are the grid ads inserted after every 4th card, up to 4 (v11
	// icon1 ad slot). Each entry must carry a non-empty URL and Image.
	InsertAds []AdItem `json:"insert_ads,omitempty"`

	// EmptyText overrides the empty-state title; empty defaults to 暂无匹配内容.
	EmptyText string `json:"empty_text,omitempty"`
	// EmptyHint overrides the empty-state hint; empty defaults to 可以切换分类或稍后重试.
	EmptyHint string `json:"empty_hint,omitempty"`

	// Error, when non-empty, switches the page to the server-rendered error
	// state (role=alert) and suppresses all normal content. It is set by the
	// page API for controlled upstream failures.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// NavItem is one header channel link.
type NavItem struct {
	Name string `json:"name"`
	Href string `json:"href"`
}

// Slide is one top carousel ad slide (v11 _rank_card.twig banner1 rows).
type Slide struct {
	// Title is the slide title/label used as the aria-label fallback.
	Title string `json:"title,omitempty"`
	// Image is the slide image URL.
	Image string `json:"image,omitempty"`
	// URL is the slide href; empty renders href="#" without target=_blank.
	URL string `json:"url,omitempty"`
	// Label is the explicit aria-label; empty falls back to Title, then 广告.
	Label string `json:"label,omitempty"`
}

// AriaLabel returns the slide aria-label (v11 _label = text|note|'广告').
func (s Slide) AriaLabel() string {
	if s.Label != "" {
		return s.Label
	}
	if s.Title != "" {
		return s.Title
	}
	return defaultAdLabel
}

// Href returns the slide href: URL when set, otherwise "#" (v11 rank.twig
// _href != ” ? _href : '#').
func (s Slide) Href() string {
	if s.URL != "" {
		return s.URL
	}
	return "#"
}

// AdItem is one inserted grid ad (v11 _rank_inserted_ad.twig icon1 row). It
// renders only when both URL and Image are non-empty (v11 filters icon1 rows
// the same way).
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Image string `json:"image,omitempty"`
	Text  string `json:"text,omitempty"`
}

// AriaLabel returns the ad label (v11 _label = text|note|'广告').
func (a AdItem) AriaLabel() string {
	if a.Text != "" {
		return a.Text
	}
	return defaultAdLabel
}

// Card is one rank card (v11 _rank_card.twig consuming a vod list item with an
// attached type_label). Fields carry the raw item; the display values are
// computed by the methods so the template stays faithful to the twig fallback
// chains without mutating the caller's data.
type Card struct {
	// ID is the content id (v11 it.id|it.vod_id), used for the link fallback.
	ID int64 `json:"id,omitempty"`
	// TypeID is the item's type id (v11 it.type_id), used by the category
	// badge and the /series/:id link branch.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the card name (v11 it.name).
	Name string `json:"name,omitempty"`
	// NameFallback is the translated fallback name (v11 it.name_fallback,
	// falling back to it.vod_name).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); normally empty and the
	// fallback applies.
	URL string `json:"url,omitempty"`
	// Pic is the poster (v11 it.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// TypeLabel is the resolved type name attached by the page API
	// (v11 it.type_label|it.type_name), the category badge's raw input.
	TypeLabel string `json:"type_label,omitempty"`
	// Class is the raw class string tag source (v11 it.class).
	Class string `json:"class,omitempty"`
	// Tag is the raw tag fallback source (v11 it.tag).
	Tag string `json:"tag,omitempty"`
	// Tags is the pre-resolved tag name list (v11 it.tags[].name).
	Tags []string `json:"tags,omitempty"`
	// Classes is the pre-resolved class name list (v11 it.classes[].name).
	Classes []string `json:"classes,omitempty"`
	// Blurb is the description snippet used as the title fallback (v11 it.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Remarks is the corner badge text used as the title fallback (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
}

// ResolvedName returns the raw card name (v11 _name = name|name_fallback).
func (c Card) ResolvedName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.NameFallback
}

// Poster returns the resolved poster image URL (v11 _pic = pic|pic_thumb,
// trimmed); an empty or "no picture" marker resolves to "", which renders the
// placeholder poster instead.
func (c Card) Poster() string {
	pic := strings.TrimSpace(c.Pic)
	if pic == "" {
		pic = strings.TrimSpace(c.PicThumb)
	}
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// Category returns the card category badge (v11 _rank_card.twig _cat): 欧美
// when the type id is 40 or the type label contains "欧美", otherwise 黑料
// (the default, which also covers type id 30 / "黑料" / "吃瓜" branches that
// all resolve back to the same default).
func (c Card) Category() string {
	raw := strings.TrimSpace(c.TypeLabel)
	if c.TypeID == 40 || strings.Contains(raw, "欧美") {
		return "欧美"
	}
	return "黑料"
}

// TagChips returns the resolved tag chips (v11 _rank_card.twig _tags): tokens
// split from Class (fallback Tag), then Tag (fallback Classes) names, deduped,
// deny-filtered, length ≤ 12, truncated to 3, defaulting to 网曝黑料/吃瓜.
func (c Card) TagChips() []string {
	var tags []string
	if raw := strings.TrimSpace(c.Class); raw != "" {
		tags = splitTags(raw)
	} else if raw := strings.TrimSpace(c.Tag); raw != "" {
		tags = splitTags(raw)
	}
	if len(tags) == 0 {
		tags = append(tags, c.Tags...)
	}
	if len(tags) == 0 {
		tags = append(tags, c.Classes...)
	}

	clean := make([]string, 0, 3)
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] || denyWords[t] || utf8.RuneCountInString(t) > 12 {
			continue
		}
		seen[t] = true
		clean = append(clean, t)
	}
	if len(clean) == 0 {
		return []string{"网曝黑料", "吃瓜"}
	}
	if len(clean) > 3 {
		clean = clean[:3]
	}
	return clean
}

// Title returns the card display title (v11 _rank_card.twig _title): the name
// by default, a long-enough distinct blurb when present, else a long-enough
// distinct remarks appended to the name.
func (c Card) Title() string {
	name := c.ResolvedName()
	blurb := strings.TrimSpace(c.Blurb)
	remarks := strings.TrimSpace(c.Remarks)
	if blurb != "" && blurb != name && utf8.RuneCountInString(blurb) >= 10 {
		return blurb
	}
	if remarks != "" && remarks != name && utf8.RuneCountInString(remarks) >= 10 && !denyWords[remarks] {
		if name != "" {
			return name + " " + remarks
		}
		return remarks
	}
	return name
}

// splitTags splits a raw class/tag string on the v11 separators, trims and
// dedupes tokens.
func splitTags(raw string) []string {
	fields := strings.Fields(tagSeparators.Replace(raw))
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		if f != "" && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// isNoPic mirrors v11 _is_nopic: an empty picture, a "[db:..." marker, or a
// file named nopic/no_pic (optionally suffixed) is treated as "no picture".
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

// DocumentTitle returns the document <title> (v11 rank.twig title block):
// Title when set, otherwise PageTitle + " - " + SiteName, otherwise SiteName
// alone (PageTitle defaults to "热门" when empty).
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

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// CardHref resolves the card link following v11 _rank_card.twig: the explicit
// URL when set, otherwise /series/{id} when the item's type is a series type,
// otherwise /play/{id}/1/1.html (url_play(id,1,1) under the default url_rule),
// otherwise "#".
func (p Page) CardHref(c Card) string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID != 0 {
		if p.isSeriesType(c.TypeID) {
			return "/series/" + strconv.FormatInt(c.ID, 10)
		}
		return "/play/" + strconv.FormatInt(c.ID, 10) + "/1/1.html"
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
// card has no usable poster (v11 _rank_card.twig placeholder image).
func (Page) PosterPlaceholder() string {
	return PlaceholderPoster
}

// AdAt returns the grid ad to render after the item at 0-based index i,
// mirroring v11 rank.twig's loop.index % 4 == 0 insertion (ads after items
// 4/8/12/16, cycling through InsertAds). A zero AdItem (empty URL) means no ad
// is inserted at this position.
func (p Page) AdAt(i int) AdItem {
	if len(p.InsertAds) == 0 {
		return AdItem{}
	}
	pos := i + 1 // 1-based loop index
	if pos%4 != 0 {
		return AdItem{}
	}
	n := pos/4 - 1 // 0-based ad slot
	if n < 0 || n >= 4 {
		return AdItem{}
	}
	a := p.InsertAds[n%len(p.InsertAds)]
	if a.URL == "" || a.Image == "" {
		return AdItem{}
	}
	return a
}

// SlideNo returns the 1-based slide number used by the carousel indicator
// aria-label (v11 "切换到第 N 条广告").
func (Page) SlideNo(i int) int { return i + 1 }

// Pagination is the server-rendered pager state (v11 rank_page/rank_per_page/
// rank_total). Page and TotalPages drive the pager; PerPage/Total are carried
// through for the wire contract. The lulu rank page renders the browse_pager
// non-template branch, so pager links are plain "?page=N".
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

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

// HasPager reports whether the pager should render (browse_pager renders only
// when total_pages > 1).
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

// TotalPage returns the clamped total page count.
func (p Pagination) TotalPage() int { return p.normalize().TotalPages }

// PageLink is one numbered pager entry (current page has Active set).
type PageLink struct {
	Num    int
	Href   string
	Active bool
}

// PageLinks returns the windowed page-number links (up to 5), faithful to
// browse_pager.twig's non-template branch: a window of at most 5 pages centered
// on the current page, clamped to [1,total].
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

// Render executes the lulu rank page template into w. Defaults are applied to a
// local copy (language, page title, empty text/hint and page number) so the
// embedded template can read fields directly without mutating the caller's
// Page.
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
	if p.EmptyHint == "" {
		p.EmptyHint = defaultEmptyHint
	}
	if p.Pagination.Page < 1 {
		p.Pagination.Page = 1
	}
	return rankTmpl.Execute(w, p)
}
