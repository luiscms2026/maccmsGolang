// Package user_ulog renders the lulu (噜噜视频) theme member-center browsing
// history page (浏览记录, GET /user/ulog, v11
// theme/lulu/html/user/ulog.twig extending _generic/member.twig) as a
// server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/user/ulog.twig (+ _generic/member.twig +
// widget/content_card.twig): ulog.twig sets page_title = T.t('member_ulog')
// (浏览记录 in zh-Hans), empty_text = T.t('ulog_empty') (还没有浏览记录) and
// tab_active = 'history', then delegates to the generic member shell. The
// generic shell renders the document title "{page_title} - {_doc_site}", the
// k-page header bar and one of three bodies: a content_card grid (items), a
// raw body_html panel, or the empty rail (empty_text). The raw body_html
// panel is intentionally not modelled here (see below).
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E +
// G08, MemberPageController.baseEnvelope()):
//
//  1. Member-center pages never emit <link rel="canonical">. v11's
//     MemberPageController omits page.canonical for every member page, so no
//     model here has a Canonical field and no template renders one — a
//     canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController never calls PageCacheGate (opt-in), so the pages
//     are per-user and structurally uncacheable. This package performs no
//     cache read/write either; render is stateless.
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise an
// id links to url_play(id,1,1) (the default url_rule /play/{id}/1/1.html);
// a card with neither URL nor id falls back to "#". The lulu ulog page never
// sets card_module, so the art/manga branches of content_card.twig are not
// reachable here and are not reproduced; the /series/:id branch needs
// lulu_series_type_ids (a theme-level config not available to this slice) and
// is likewise out of scope — the internal page API should pre-resolve Card.URL
// when a site overrides url_rule (the fallback only applies when URL is
// empty).
//
// The raw body_html panel (`body_html|raw` in member.twig) is intentionally
// absent: it is a trusted-HTML escape hatch that the ulog controller never
// populates, and reproducing it would widen the no-JS/escaping surface for
// nothing. The empty_text default and the items grid cover every state the
// lulu ulog page can actually produce.
package user_ulog

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed ulog.html
var templatesFS embed.FS

// tmpl parses the embedded template; ParseFS names it by its base name
// ("ulog.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var tmpl = template.Must(template.ParseFS(templatesFS, "ulog.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n member_ulog (zh-Hans) "浏览记录".
	defaultPageTitle = "浏览记录"
	// defaultEmptyText is v11 i18n ulog_empty (zh-Hans) "还没有浏览记录".
	defaultEmptyText = "还没有浏览记录"
	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The content_card
	// no-pic placeholder image lives under this prefix; the page API should
	// emit the same server-resolved path, this constant is the built-in
	// fallback.
	defaultAssetBase = "/theme/lulu/asset"
)

// PlaceholderPoster is the placeholder poster asset rendered when a card has
// no usable poster image (v11 content_card.twig asset('images/placeholder/
// poster-1.svg') resolved against the built-in lulu pack). The lulu ulog page
// never sets card_module, so it always uses the vod poster placeholder.
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// Page is the typed model for the lulu member-center browsing-history first
// screen. Every field that reaches the browser is escaped contextually by
// html/template. Member pages have no canonical/robots/alternates (see the
// package doc), so those fields are structurally absent.
//
// SiteName/Description/Keywords and each Card.URL / Card.Sub are resolved by
// the internal page API before rendering (the SSR process never talks to
// business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Description is the SEO meta description (v11 seo_meta site.description
	// fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta site.keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the k-page header bar title and the <title> seed (v11
	// page_title = T.t('member_ulog', lang) = "浏览记录" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Items are the browsing-history content cards rendered in the grid (v11
	// member.twig items). Empty renders the empty rail.
	Items []Card `json:"items,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "还没有浏览记录" (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Card is one browsing-history content card (v11 widget/content_card.twig
// consuming a record row). It mirrors the fields content_card.twig reads for
// the generic (vod) card view, plus the optional secondary line inputs (sub/
// blurb/year/area).
type Card struct {
	// ID is the content id (v11 it.id), used for the link fallback.
	ID int64 `json:"id,omitempty"`
	// Name is the card title (v11 it.name).
	Name string `json:"name,omitempty"`
	// NameFallback is the translated fallback title (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); it always wins over the id
	// derivation. The internal page API should pre-resolve url_play(id,1,1)
	// here when a site overrides url_rule.
	URL string `json:"url,omitempty"`
	// Pic is the poster (v11 it.pic); PicThumb wins when present.
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail poster, preferred over Pic (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner badge (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the pre-resolved secondary line (v11 it.sub fallback it.blurb);
	// when empty (or equal to the resolved title) the secondary line is
	// derived from Year · Area.
	Sub string `json:"sub,omitempty"`
	// Year is the release year used for the secondary line (v11 it.year).
	Year int `json:"year,omitempty"`
	// Area is the region label used for the secondary line (v11 it.area).
	Area string `json:"area,omitempty"`
}

// DocumentTitle builds the document <title> (v11 member.twig title block
// "{_title} - {_doc_site}"). v11 always emits the " - " separator, even when
// the site name is empty.
func (p Page) DocumentTitle() string {
	pt := p.PageTitle
	if pt == "" {
		pt = defaultPageTitle
	}
	return pt + " - " + p.SiteName
}

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// Title returns the resolved card title: Name, else NameFallback (v11
// _name = name|name_fallback). An empty result renders no title line.
func (c Card) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return c.NameFallback
}

// CardHref resolves the card link following v11 content_card.twig (generic
// branch): the explicit URL when set, otherwise url_play(id,1,1) (the default
// url_rule /play/{id}/1/1.html), otherwise "#".
func (c Card) CardHref() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID != 0 {
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

// Poster returns the resolved poster image URL (v11 _pic = pic_thumb|pic,
// trimmed); an empty or "no picture" placeholder marker resolves to "", which
// renders the placeholder poster instead.
func (c Card) Poster() string {
	pic := strings.TrimSpace(c.PicThumb)
	if pic == "" {
		pic = strings.TrimSpace(c.Pic)
	}
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// Meta returns the secondary line following v11 content_card.twig: the
// trimmed sub/blurb when it is neither empty nor equal to the resolved title;
// otherwise it derives "year · area", "year" or "area"; otherwise "".
func (c Card) Meta() string {
	sub := strings.TrimSpace(c.Sub)
	if sub != "" && sub != c.Title() {
		return sub
	}
	area := strings.TrimSpace(c.Area)
	if c.Year != 0 && area != "" {
		return strconv.Itoa(c.Year) + " · " + area
	}
	if c.Year != 0 {
		return strconv.Itoa(c.Year)
	}
	if area != "" {
		return area
	}
	return ""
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

// Render executes the lulu browsing-history page template into w. Defaults
// are applied to a local copy (language, page title and empty text) so the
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
	return tmpl.Execute(w, p)
}
