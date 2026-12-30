// Package topic_detail renders the lulu (噜噜视频) theme topic (专题) detail
// page (v11 theme/lulu/html/topic/detail.twig) as a server-side, JavaScript-
// free first screen.
//
// It is a self-contained feature slice: it owns the typed detail model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 topic/detail.twig and its components (_generic/detail.twig +
// widget/content_card.twig + widget/cover_ratio.twig + widget/i18n.twig +
// layout/base.twig document-shell essentials): the document title and SEO
// metadata, the page title bar, the cover, the topic body (name, remarks
// badge, blurb/sub, content) and the "专题内容" items grid are fully
// server-rendered. The theme's htmx fragment swapping and popup scripts are
// progressive enhancement and are intentionally absent here so the first
// screen stays readable and navigable without JavaScript.
//
// Faithful to v11 data:
//
//   - topic/detail.twig sets `seo_seos = 'topicd'`; the _generic/detail.twig
//     title block appends `seos.topicd_name` as a "_" suffix between the topic
//     name and the site suffix (the same pattern art_detail reproduces for
//     `artd_name`). DetailName carries that resolved suffix.
//   - The topic row carries no `type_id` (TopicPublicService class comment),
//     so cover_ratio.twig emits no aspect-ratio style: the cover renders with
//     no style attribute. The row also carries no `classes`/`class` (its tags
//     live under the separate `tags` key, which _generic/detail.twig does not
//     read) and no top-level `year`/`area` (those live inside `extend`), so
//     the generic detail body renders neither the tag list nor the year·area
//     meta line. All three absences are reproduced, not invented.
//   - The Topic controller (app/web/controller/Topic.php) passes the
//     aggregated content under `items` (relatedContent), never under
//     `related`, so the _generic/detail.twig related grid is empty in
//     practice; the Related field is kept for _generic/detail.twig parity and
//     is documented as such.
//   - `social_meta` renders og:type "article" for topic
//     (app/common/util/SocialMeta.php KINDS); JSON-LD structured data is
//     intentionally omitted (D05 domain note H.3 — the sibling lulu art/actor
//     detail packages make the same documented omission).
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders topic.content via `|raw` (trusted stored HTML); the Go
//     renderer escapes it so the no-JS first screen cannot inject markup.
//
//  2. URL generation (content_card url_art/url_manga/url_play and the
//     /series/{id} branch) is owned by the D05 url_rule service in the server
//     module, which this standalone ssr module cannot import. The item href
//     therefore accepts a provider-resolved URL and only applies v11's own
//     factory-default fallback chain when it is absent (url -> url_art ->
//     url_manga -> /series/{id} for a series type -> url_play(id,1,1) -> "#");
//     the raw ids are still carried so the provider-side contract is complete.
package topic_detail

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n topic_detail (zh-Hans) "专题详情".
	defaultPageTitle = "专题详情"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the topic or
// an item card has no usable image (v11 asset('images/placeholder/poster-1.svg')
// resolved against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu topic detail first screen. Every field
// that reaches the browser is escaped contextually by html/template except
// Topic.Content, which is a documented, escaped divergence from v11's `|raw`
// (see the package comment).
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the topic row, the aggregated items grid and the optional
// related grid are produced by the internal page API before rendering (the SSR
// process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty,
	// DocumentTitle falls back to "{name}[_topicd_name] - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des,
	// already resolved from seos.topicd_des + topic.seo_des/blurb by the
	// provider).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key, already
	// resolved from seos.topicd_key + topic.seo_key/tags by the provider).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// DetailName is the SEO title suffix (v11 theme('seos').topicd_name),
	// appended as "_topicd_name" between the topic name and the site suffix.
	DetailName string `json:"detail_name,omitempty"`

	// PageTitle is the title-bar text (v11 page_title = T.t('topic_detail')
	// = "专题详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of
	// vod type ids whose cards link to /series/:id instead of /play/:id/1/1.
	// Used only by the items grid's content_card href fallback.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Topic is the topic detail row.
	Topic Topic `json:"topic"`

	// Items is the aggregated content grid (v11 detail_extra block consuming
	// `items` = TopicPublicService::relatedContent items).
	Items []Item `json:"items,omitempty"`

	// Related is the optional related-content grid (v11 _generic/detail.twig
	// `related`). v11's Topic controller passes items, not related, so the
	// topic detail page renders no related grid in practice; the field is kept
	// for _generic/detail.twig parity. RelatedList caps it at 12 items
	// (v11 `related|slice(0, 12)`).
	Related []RelatedCard `json:"related,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Topic is the topic detail row consumed by _generic/detail.twig as `_it`. It
// deliberately omits the fields the topic row does not carry (type_id, class/
// classes, top-level year/area): the generic detail body renders neither a
// cover aspect-ratio, a tag list nor a year·area meta line for a topic.
type Topic struct {
	// ID is the topic id (v11 topic.id), carried for the wire contract.
	ID int64 `json:"id"`
	// Name is the topic display name (v11 _name); it drives the <title>, <h1>
	// and social-meta title. Empty falls back to "专题详情".
	Name string `json:"name,omitempty"`
	// Pic is the topic cover (v11 _it.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 _it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner badge (v11 _it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the secondary intro line (v11 _it.blurb, wins over Sub).
	Blurb string `json:"blurb,omitempty"`
	// Sub is the secondary intro line fallback (v11 _it.sub).
	Sub string `json:"sub,omitempty"`
	// Content is the topic body (v11 _it.content); escaped on render (v11
	// uses |raw).
	Content string `json:"content,omitempty"`
}

// Item is one aggregated content entry in the "专题内容" grid (v11
// TopicPublicService::formatRelatedItem + the topic/detail.twig detail_extra
// URL-resolution block). It mirrors the fields content_card.twig reads.
type Item struct {
	// Mid is the module id (v11 it.mid): 1=vod, 2=art, 12=manga. It selects
	// the factory-default link branch (url_art for 2, url_manga for 12).
	Mid int64 `json:"mid,omitempty"`
	// ID is the content id (v11 it.id), used by the link fallback.
	ID int64 `json:"id,omitempty"`
	// TypeID is the item's vod type id (v11 it.type_id), used by the
	// /series/:id branch.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the card title (v11 it.name).
	Name string `json:"name"`
	// NameFallback is the translated fallback title (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); empty falls back to the
	// mid/id-derived link. The topic detail_extra block never reads a stored
	// URL (formatRelatedItem has none), so this is normally empty and the
	// fallback applies.
	URL string `json:"url,omitempty"`
	// Pic is the poster (v11 it.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner badge (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the secondary line (v11 it.sub, wins over Blurb).
	Sub string `json:"sub,omitempty"`
	// Blurb is the secondary line fallback (v11 it.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Year is the year meta fallback (v11 it.year, "0" filtered out).
	Year string `json:"year,omitempty"`
	// Area is the area meta fallback (v11 it.area).
	Area string `json:"area,omitempty"`
}

// RelatedCard is one content_card.twig entry in the related grid. It mirrors
// content_card.twig's field reads for the vod module (card_module empty).
type RelatedCard struct {
	ID           int64  `json:"id,omitempty"`
	TypeID       int64  `json:"type_id,omitempty"`
	Name         string `json:"name"`
	NameFallback string `json:"name_fallback,omitempty"`
	URL          string `json:"url,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Remarks      string `json:"remarks,omitempty"`
	Sub          string `json:"sub,omitempty"`
	Blurb        string `json:"blurb,omitempty"`
	Year         string `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`
}

// DocumentTitle returns the document <title> (v11 title block): the explicit
// Title (seo_ai.title) when set, otherwise "{name}[_topicd_name] - {site}"
// with name falling back to "专题详情".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Topic.Title()
	if p.DetailName != "" {
		name += "_" + p.DetailName
	}
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// BarTitle returns the page title-bar text (v11 page_title), defaulting to
// "专题详情".
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) used when the topic or an item card has no usable image.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// RelatedList returns up to 12 related items (v11 `related|slice(0, 12)`).
func (p Page) RelatedList() []RelatedCard {
	if len(p.Related) <= 12 {
		return p.Related
	}
	return p.Related[:12]
}

// ItemHref resolves an item-card link following v11 topic/detail.twig
// detail_extra + content_card.twig: the explicit URL when set, otherwise
// url_art(id) for mid 2, url_manga(id) for mid 12, /series/{id} for a series
// type, url_play(id,1,1) otherwise (the default url_rule /play/{id}/1/1.html),
// and "#" for an id-less card.
func (p Page) ItemHref(it Item) string {
	if it.URL != "" {
		return it.URL
	}
	switch it.Mid {
	case 2:
		return "/art/" + strconv.FormatInt(it.ID, 10) + ".html"
	case 12:
		return "/manga/" + strconv.FormatInt(it.ID, 10) + ".html"
	}
	if it.ID == 0 {
		return "#"
	}
	if p.isSeriesType(it.TypeID) {
		return "/series/" + strconv.FormatInt(it.ID, 10)
	}
	return "/play/" + strconv.FormatInt(it.ID, 10) + "/1/1.html"
}

// CardHref resolves the related-card link following v11 content_card.twig: the
// explicit URL when set, otherwise /series/{id} for a series type, otherwise
// /play/{id}/1/1.html (url_play(id,1,1) under the default url_rule), otherwise
// "#".
func (p Page) CardHref(c RelatedCard) string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID == 0 {
		return "#"
	}
	if p.isSeriesType(c.TypeID) {
		return "/series/" + strconv.FormatInt(c.ID, 10)
	}
	return "/play/" + strconv.FormatInt(c.ID, 10) + "/1/1.html"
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

// Title returns the topic display name, falling back to v11's "专题详情".
func (t Topic) Title() string {
	if t.Name != "" {
		return t.Name
	}
	return defaultPageTitle
}

// Poster returns the topic cover URL: pic, else pic_thumb, else "" (the
// template then renders the placeholder). It mirrors the generic detail
// template's `_pic = _it.pic|default(_it.pic_thumb)` with no "no pic" sentinel
// check (the sentinel check is only applied by content_card.twig).
func (t Topic) Poster() string {
	if t.Pic != "" {
		return t.Pic
	}
	return t.PicThumb
}

// SocialImage returns the social-meta image URL: the topic pic only (v11
// seo_meta.twig `_sm_item.pic`, which does not fall back to pic_thumb). It
// feeds og:image/twitter:image and, unlike the cover, stays empty when only a
// thumbnail is present.
func (t Topic) SocialImage() string {
	return t.Pic
}

// Subtext returns the secondary intro line (v11 `_it.blurb|default(_it.sub)`).
func (t Topic) Subtext() string {
	if t.Blurb != "" {
		return t.Blurb
	}
	return t.Sub
}

// Title returns the item-card display name (v11 content_card.twig
// `_name = name|name_fallback`).
func (it Item) Title() string {
	if it.Name != "" {
		return it.Name
	}
	return it.NameFallback
}

// Poster returns the item-card image URL: pic, else pic_thumb (trimmed),
// resolving a "no pic" sentinel to "" so the placeholder renders (v11
// content_card.twig `_pic` + `_is_nopic`).
func (it Item) Poster() string {
	pic := strings.TrimSpace(it.Pic)
	if pic == "" {
		pic = strings.TrimSpace(it.PicThumb)
	}
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// Meta returns the item-card secondary line (v11 content_card.twig `_sub`):
// Sub, else Blurb, when present and distinct from the title; otherwise the
// year·area fallback chain.
func (it Item) Meta() string {
	name := it.Title()
	sub := it.Sub
	if sub == "" {
		sub = it.Blurb
	}
	if sub != "" && sub != name {
		return sub
	}
	var parts []string
	if it.Year != "" && it.Year != "0" {
		parts = append(parts, it.Year)
	}
	if it.Area != "" {
		parts = append(parts, it.Area)
	}
	return strings.Join(parts, " · ")
}

// Title returns the related-card display name (v11 content_card.twig
// `_name = name|name_fallback`).
func (c RelatedCard) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return c.NameFallback
}

// Poster returns the related-card image URL: pic, else pic_thumb (trimmed),
// resolving a "no pic" sentinel to "" so the placeholder renders (v11
// content_card.twig `_pic` + `_is_nopic`).
func (c RelatedCard) Poster() string {
	pic := strings.TrimSpace(c.Pic)
	if pic == "" {
		pic = strings.TrimSpace(c.PicThumb)
	}
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// Meta returns the related-card secondary line (v11 content_card.twig `_sub`):
// Sub, else Blurb, when present and distinct from the title; otherwise the
// year·area fallback chain.
func (c RelatedCard) Meta() string {
	name := c.Title()
	sub := c.Sub
	if sub == "" {
		sub = c.Blurb
	}
	if sub != "" && sub != name {
		return sub
	}
	var parts []string
	if c.Year != "" && c.Year != "0" {
		parts = append(parts, c.Year)
	}
	if c.Area != "" {
		parts = append(parts, c.Area)
	}
	return strings.Join(parts, " · ")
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

// Render executes the lulu topic detail template into w. The language default
// is applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
