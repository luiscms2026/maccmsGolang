// Package actor_detail renders the lulu (噜噜视频) theme actor detail page
// (v11 theme/lulu/html/actor/detail.twig) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed detail model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 actor/detail.twig and its components (_generic/detail.twig +
// widget/content_card.twig + widget/cover_ratio.twig + widget/i18n.twig +
// layout/base.twig document-shell essentials): the document title and SEO
// metadata, the page title bar, the cover, the profile body (name, remarks
// badge, tags, year·area meta, blurb/sub, content) and the optional related
// grid are fully server-rendered. The theme's htmx fragment swapping, theme
// toggle and popup scripts are progressive enhancement and are intentionally
// absent here so the first screen stays readable and navigable without
// JavaScript.
//
// The generic detail template renders the related grid only when its `related`
// variable is populated. v11's Actor controller (app/web/controller/Actor.php)
// passes `related_vods`/`roles`, not `related`, so the lulu actor detail page
// renders no related grid in practice — the Related field is kept for
// _generic/detail.twig parity and future wiring, and is documented as such.
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders actor.content via `|raw` (trusted stored HTML); the Go
//     renderer escapes it so the no-JS first screen cannot inject markup.
//
//  2. URL generation (content_card url_play/url_series) is owned by the D05
//     url_rule service in the server module, which this standalone ssr module
//     cannot import. The related-card href therefore accepts a provider-
//     resolved URL and only applies v11's own fallback chain when it is absent
//     (url -> /series/:id for a series type -> url_play(id,1,1) -> "#"); the
//     raw IDs are still carried so the provider-side contract is complete.
//
// JSON-LD structured data is intentionally omitted: D05 domain note H.3 marks
// whether structured data must land this round as a pending author decision.
package actor_detail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(i18n.New("detail.html", "lulu").ParseFS(detailFS, "detail.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_actor_detail (zh-Hans) "演员详情".
	defaultPageTitle = "演员详情"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The poster
	// placeholder image lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when the actor or
// a related card has no usable image (v11 asset('images/placeholder/poster-1.svg')
// resolved against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu actor detail first screen. Every field
// that reaches the browser is escaped contextually by html/template except
// Actor.Content, which is a documented, escaped divergence from v11's `|raw`
// (see the package comment).
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the actor row and the optional related grid are produced by the
// internal page API before rendering (the SSR process never talks to business
// storage).
type Page struct {
	BodyHTML template.HTML `json:"-"`
	Social   template.HTML `json:"-"`
	Routing  *i18n.Routing `json:"-"`
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocTitle
	// falls back to "{name} - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar text (v11 page_title = T.t('pt_actor_detail')
	// = "演员详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// CoverW/CoverH are the resolved cover aspect-ratio dimensions (v11
	// cover_ratio.twig → mac_type_cover(type_id)); when both are positive the
	// cover renders the v11 `aspect-ratio: W / H` style, otherwise no style.
	CoverW int `json:"cover_w,omitempty"`
	CoverH int `json:"cover_h,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of
	// vod type ids whose cards link to /series/:id instead of /play/:id/1/1.
	// Used only by the related grid's content_card href fallback.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Actor is the actor detail row.
	Actor Actor `json:"actor"`

	// Related is the optional related-content grid (v11 _generic/detail.twig
	// `related`). v11's Actor controller passes related_vods, not related, so
	// the actor detail page renders no related grid in practice; the field is
	// kept for _generic/detail.twig parity. RelatedList caps it at 12 items
	// (v11 `related|slice(0, 12)`).
	Related []RelatedCard `json:"related,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Actor is the actor detail row consumed by _generic/detail.twig as `_it`.
type Actor struct {
	// ID is the actor id (v11 actor.id), carried for the wire contract and for
	// the cover-ratio source (type_id).
	ID int64 `json:"id"`
	// TypeID is the actor type id (v11 actor.type_id); the page API resolves
	// it into CoverW/CoverH.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the actor display name (v11 _name); it drives the <title>, <h1>
	// and social-meta title. Empty falls back to "演员详情".
	Name string `json:"name,omitempty"`
	// Pic is the actor photo (v11 _it.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 _it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Class is the fallback tag source (v11 _it.class), a comma-separated
	// string split verbatim (no trim) when Classes is empty.
	Class string `json:"class,omitempty"`
	// Classes are the already-resolved tags (v11 _it.classes); they win over
	// Class exactly like the Twig `classes|length` guard.
	Classes []string `json:"classes,omitempty"`
	// Year is the v11 _it.year meta component ("0"/empty are filtered out).
	Year string `json:"year,omitempty"`
	// Area is the v11 _it.area meta component ("0"/empty are filtered out).
	Area string `json:"area,omitempty"`
	// Remarks is the corner badge (v11 _it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the secondary intro line (v11 _it.blurb, wins over Sub).
	Blurb string `json:"blurb,omitempty"`
	// Sub is the secondary intro line fallback (v11 _it.sub).
	Sub string `json:"sub,omitempty"`
	// Content is the profile text (v11 _it.content); escaped on render (v11
	// uses |raw).
	Content string `json:"content,omitempty"`
}

// RelatedCard is one content_card.twig entry in the related grid (a
// PublicVodListItem, the actor's work). It mirrors content_card.twig's field
// reads for the vod module (card_module empty).
type RelatedCard struct {
	// ID is the content id (v11 it.id), used by the link fallback.
	ID int64 `json:"id,omitempty"`
	// TypeID is the item's type id (v11 it.type_id), used by the /series/:id
	// branch of content_card.twig.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the card title (v11 it.name).
	Name string `json:"name"`
	// NameFallback is the translated fallback title (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); empty falls back to the
	// id-derived link.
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

// DocumentTitle returns the document <title> (v11 title block): the explicit
// Title (seo_ai.title) when set, otherwise "{name} - {site}" with name falling
// back to "演员详情".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Actor.Name
	if name == "" {
		name = p.BarTitle()
	}
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// BarTitle returns the page title-bar text (v11 page_title), defaulting to
// "演员详情".
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return i18n.T("lulu", "pt_actor_detail", p.Lang, defaultPageTitle)
}

// BackHref returns the back link target, language-prefixed for a non-default
// language (v11 LangPrefixedLinks: /en/... back stays on /en/).
func (p Page) BackHref() string {
	if prefix := p.Routing.Prefix(p.Lang); prefix != "" {
		return prefix
	}
	return "/"
}

// CoverStyleAttr returns the resolved cover aspect-ratio style attribute value
// (v11 cover_ratio.twig `style_attr`), or "" when the dimensions are not both
// positive (no style attribute is rendered then). It is composed only from the
// numeric CoverW/CoverH dimensions, so it is returned as a template.CSS
// (trusted CSS) to avoid html/template's CSS-value escaping neutralizing the
// `/` in the `W / H` ratio.
func (p Page) CoverStyleAttr() template.CSS {
	if p.CoverW <= 0 || p.CoverH <= 0 {
		return ""
	}
	return template.CSS(fmt.Sprintf("aspect-ratio: %d / %d; --k-cover-ratio: %d / %d; height: auto;", p.CoverW, p.CoverH, p.CoverW, p.CoverH))
}

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) used when the actor or a related card has no usable image.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// RelatedList returns up to 12 related items (v11 `related|slice(0, 12)`). The
// cap is applied at render time so Render stays faithful even when the caller
// passes more.
func (p Page) RelatedList() []RelatedCard {
	if len(p.Related) <= 12 {
		return p.Related
	}
	return p.Related[:12]
}

// CardHref resolves the related-card link following v11 content_card.twig: the
// explicit URL when set, otherwise /series/{id} when the item's type is a
// series type, otherwise /play/{id}/1/1.html (url_play(id,1,1) under the
// default url_rule), otherwise "#".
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

// Title returns the actor display name, falling back to v11's "演员详情".
func (a Actor) Title() string {
	if a.Name != "" {
		return a.Name
	}
	return defaultPageTitle
}

// Poster returns the actor photo URL: pic, else pic_thumb, else "" (the
// template then renders the server-side placeholder). It mirrors the generic
// detail template's `_pic = _it.pic|default(_it.pic_thumb)` with no "no pic"
// sentinel check (the sentinel check is only applied by content_card.twig).
func (a Actor) Poster() string {
	if a.Pic != "" {
		return a.Pic
	}
	return a.PicThumb
}

// Tags returns the actor tags (v11 `_tags`): Classes when non-empty, otherwise
// Class split by comma verbatim (no trim, matching Twig's `split(',')`).
func (a Actor) Tags() []string {
	if len(a.Classes) > 0 {
		return a.Classes
	}
	if a.Class != "" {
		return strings.Split(a.Class, ",")
	}
	return nil
}

// TagList returns up to 6 tags (v11 `_tags|slice(0, 6)`).
func (a Actor) TagList() []string {
	return limitStrings(a.Tags(), 6)
}

// Meta joins the non-empty year and area with " · " (v11 `_meta` block,
// filtering empty/"0" values).
func (a Actor) Meta() string {
	var parts []string
	if a.Year != "" && a.Year != "0" {
		parts = append(parts, a.Year)
	}
	if a.Area != "" && a.Area != "0" {
		parts = append(parts, a.Area)
	}
	return strings.Join(parts, " · ")
}

// Subtext returns the secondary intro line (v11 `_it.blurb|default(_it.sub)`).
func (a Actor) Subtext() string {
	if a.Blurb != "" {
		return a.Blurb
	}
	return a.Sub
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

// limitStrings truncates s to at most n leading elements (nil-safe, matches
// v11 slice semantics of returning the whole list when it is shorter than n).
func limitStrings(s []string, n int) []string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n]
}

// Render executes the lulu actor detail template into w. The language default
// is applied to a local copy so the embedded template can read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return detailTmpl.Execute(w, p)
}
