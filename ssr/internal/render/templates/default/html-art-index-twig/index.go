// Package artindex renders the default theme 文章/小说频道首页 (`/art` and
// `/:lang/art`, v11 `Art::index()`, theme/default/html/art/index.twig +
// widget/art_box.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/art/index.twig + widget/art_box.twig):
// the first screen — the document shell (title = `_an - site.name`, where
// `_an = arti_name ?: maccms.seo.art.name`; meta keywords = `_ak,site.name`;
// meta description = `_ad,site.name`; canonical + hreflang alternates), the
// 小说快捷入口 dock (`#art-channel-rank`), the 分类 chip nav (`type_items`) or
// the 进入分类筛选 exit link (`type_root`), the 热门榜 rank list (`hot_items`,
// order hits_week, ≤10) and the 最新小说 section (`latest_items`, order time,
// ≤20: grid cards with cover + artlist rows without cover) — is fully
// server-rendered and readable/navigable without JavaScript. The v11
// `novel_filter` progressive filter, the deferred-cover lazyload swap, the
// `data-channel-type-exit` telemetry handler and the pager jump box are
// progressive enhancement driven by JavaScript and are intentionally absent
// here (no <script>, no javascript: URLs) so the first screen stays readable
// without JavaScript.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in
// href/src/style attributes (javascript: becomes #ZgotmplZ). The item cover
// (Pic), item link (URL) and category link (TypeLink.URL) are resolved by the
// server (img_url / url_art / url_type); this package only renders the values
// it receives, with URL fallbacks to the v11 default url_rule templates
// (`/art/{id}.html` for url_art and `/type/{en}.html` for url_type) when the
// integrator has not resolved an explicit link (the SSR module and the server
// module are separate Go modules).
//
// The art channel home has no pager in v11: `Art::index()` does not pass a
// `pagination` object, so the title block's `pagination.page ?? 1` is always 1
// and the page never renders a page suffix or pager.
//
// The directory is named "default/html-art-index-twig" (mirroring the theme id
// and page id); "default" is a Go reserved keyword, so the package is named
// artindex (the sibling art_read slice uses artread, art_show uses artshow).
package artindex

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

// DefaultArtName is the v11 factory SEO name for the article channel
// (`maccms.seo.art.name`), used when the integrator resolves no explicit name.
const DefaultArtName = "文章首页"

// DefaultArtKey is the v11 factory SEO keywords for the article channel
// (`maccms.seo.art.key`), used when the integrator resolves no explicit key.
const DefaultArtKey = "新闻资讯,娱乐新闻,八卦娱乐,狗仔队,重大事件"

// DefaultArtDes is the v11 factory SEO description for the article channel
// (`maccms.seo.art.des`), used when the integrator resolves no explicit
// description.
const DefaultArtDes = "提供最新最快的新闻资讯"

// v11 default url_rule templates (see ConfigService factory defaults).
const (
	artURLFmt  = "/art/%d.html"
	typeURLFmt = "/type/%s.html"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// Art::index for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeLink is one category link in the channel nav (v11
// type_items/type_root). URL is resolved server-side via url_type({en}).
type TypeLink struct {
	// ID is the category id (v11 type.id).
	ID int64 `json:"id,omitempty"`
	// En is the category url alias (v11 type.en).
	En string `json:"en,omitempty"`
	// Name is the category display name (v11 type.name).
	Name string `json:"name,omitempty"`
	// URL is the resolved category page link (v11 url_type({en: type.en})).
	// When empty, Href falls back to the v11 default /type/{en}.html.
	URL string `json:"url,omitempty"`
}

// Href resolves the category link (v11 url_type({en: type.en})): the explicit
// URL wins, otherwise the default /type/{en}.html when En is set, otherwise
// "#".
func (t TypeLink) Href() string {
	if t.URL != "" {
		return t.URL
	}
	if t.En != "" {
		return fmt.Sprintf(typeURLFmt, t.En)
	}
	return "#"
}

// ArtItem is one article/novel entry. It re-declares the render half of the
// v11 item shape used by the art/index rank/grid cards and the art_box row:
// the name, the pre-resolved url_art link, the pre-resolved cover (img_url),
// the summary, the serial status, the author, the read count and the
// pre-formatted update time (friendly_date_i18n).
type ArtItem struct {
	// ID is the article id (v11 item.id), used for the url_art(id) href
	// fallback when URL is empty.
	ID int64 `json:"id,omitempty"`
	// URL is the resolved detail link (v11 url_art(item.id)). When empty,
	// Href falls back to the v11 default /art/{id}.html.
	URL string `json:"url,omitempty"`
	// Name is the article name (v11 item.name).
	Name string `json:"name"`
	// Pic is the cover image URL with img_url already applied (v11
	// item.pic|img_url). Empty means the entry has no cover: it renders as a
	// text row (art_box) instead of a grid/rank card.
	Pic string `json:"pic,omitempty"`
	// Author is the article author (v11 item.author).
	Author string `json:"author,omitempty"`
	// Remarks is the serial status text (v11 item.remarks, e.g. 完结/连载中).
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the article summary (v11 item.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Hits is the read count (v11 item.hits).
	Hits int64 `json:"hits,omitempty"`
	// UpdatedAt is the pre-formatted update time (v11 friendly_date_i18n).
	UpdatedAt string `json:"updated_at,omitempty"`
}

// Href resolves the item link (v11 url_art(item.id)): the explicit URL wins,
// otherwise the default /art/{id}.html when ID is set, otherwise "#".
func (a ArtItem) Href() string {
	if a.URL != "" {
		return a.URL
	}
	if a.ID != 0 {
		return fmt.Sprintf(artURLFmt, a.ID)
	}
	return "#"
}

// HasPic reports whether the entry has a cover (v11 item.pic|default("")).
func (a ArtItem) HasPic() bool { return a.Pic != "" }

// Subtitle returns the rank/grid card subtitle (v11
// `item.author|default(item.remarks|default('小说'))`).
func (a ArtItem) Subtitle() string {
	if a.Author != "" {
		return a.Author
	}
	if a.Remarks != "" {
		return a.Remarks
	}
	return "小说"
}

// HasSubtitleLang reports whether the subtitle <em> carries the
// data-lang="string_art" marker (v11: only when both author and remarks are
// empty, i.e. the fallback "小说" text is shown).
func (a ArtItem) HasSubtitleLang() bool {
	return a.Author == "" && a.Remarks == ""
}

// Ended reports whether the serial status marks the article as finished
// (v11 art_box `_ended = _remarks and ('完结' in _remarks)`).
func (a ArtItem) Ended() bool {
	return a.Remarks != "" && strings.Contains(a.Remarks, "完结")
}

// StatusClass returns the artlist status modifier class (v11 art_box
// `artlist_status--end` / `artlist_status--ongoing`).
func (a ArtItem) StatusClass() string {
	if a.Ended() {
		return "artlist_status--end"
	}
	return "artlist_status--ongoing"
}

// Page is the typed model for the default theme 文章/小说频道首页 first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
type Page struct {
	// SiteName is site.name, the <title> suffix and the SEO meta suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty it is derived
	// from ArtName and SiteName (v11 title block `{{ _an }} - {{ site.name }}`).
	Title string `json:"title,omitempty"`
	// Keywords is an explicit meta keywords override. When empty it is derived
	// from ArtKey and SiteName (v11 `{{ _ak }},{{ site.name }}`).
	Keywords string `json:"keywords,omitempty"`
	// Description is an explicit meta description override. When empty it is
	// derived from ArtDes and SiteName (v11 `{{ _ad }},{{ site.name }}`).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, fixed /art for the
	// default language, /:lang/art for a non-default language).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 lang). Empty means the default
	// language; a non-empty Lang drives the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// ArtName is the resolved article channel SEO name (v11 `_an =
	// arti_name ?: maccms.seo.art.name`). Empty falls back to DefaultArtName.
	ArtName string `json:"art_name,omitempty"`
	// ArtKey is the resolved article channel SEO keywords (v11 `_ak =
	// arti_key ?: maccms.seo.art.key`). Empty falls back to DefaultArtKey.
	ArtKey string `json:"art_key,omitempty"`
	// ArtDes is the resolved article channel SEO description (v11 `_ad =
	// arti_des ?: maccms.seo.art.des`). Empty falls back to DefaultArtDes.
	ArtDes string `json:"art_des,omitempty"`

	// TypeRoot is the first top-level art category (v11 type_root, mid = 2).
	// It drives the 进入分类筛选 exit link and the 更多 links; nil (or no en)
	// means the channel has no type to filter into.
	TypeRoot *TypeLink `json:"type_root,omitempty"`
	// TypeItems are the category chips (v11 type_items, at most 16).
	TypeItems []TypeLink `json:"type_items,omitempty"`
	// HotItems is the 热门榜 rank list (v11 hot_items, order hits_week, ≤10).
	HotItems []ArtItem `json:"hot_items,omitempty"`
	// LatestItems is the 最新小说 list (v11 latest_items, order time, ≤20).
	LatestItems []ArtItem `json:"latest_items,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the channel content (the SSR must not
	// leak internal failure details to the browser).
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// ArtNameOr returns the resolved channel SEO name, falling back to the v11
// factory default (maccms.seo.art.name).
func (p Page) ArtNameOr() string {
	if p.ArtName != "" {
		return p.ArtName
	}
	return DefaultArtName
}

// ArtKeyOr returns the resolved channel SEO keywords, falling back to the v11
// factory default (maccms.seo.art.key).
func (p Page) ArtKeyOr() string {
	if p.ArtKey != "" {
		return p.ArtKey
	}
	return DefaultArtKey
}

// ArtDesOr returns the resolved channel SEO description, falling back to the
// v11 factory default (maccms.seo.art.des).
func (p Page) ArtDesOr() string {
	if p.ArtDes != "" {
		return p.ArtDes
	}
	return DefaultArtDes
}

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "{ArtName} - {SiteName}" (v11 title block).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.ArtNameOr() + " - " + p.SiteName
}

// MetaKeywords resolves the SEO meta keywords: an explicit Keywords wins;
// otherwise "{ArtKey},{SiteName}" (v11 meta block).
func (p Page) MetaKeywords() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return p.ArtKeyOr() + "," + p.SiteName
}

// MetaDescription resolves the SEO meta description: an explicit Description
// wins; otherwise "{ArtDes},{SiteName}" (v11 meta block).
func (p Page) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return p.ArtDesOr() + "," + p.SiteName
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// HasTypeHref reports whether the type_root exit/更多 link renders (v11
// `_type_href = _type and _type.en ? url_type(...) : ""`): only when a
// type_root with a non-empty en alias exists.
func (p Page) HasTypeHref() bool {
	return p.TypeRoot != nil && p.TypeRoot.En != ""
}

// TypeHref resolves the type_root link (v11 `_type_href`). It returns "" when
// there is no type_root.
func (p Page) TypeHref() string {
	if p.TypeRoot == nil {
		return ""
	}
	return p.TypeRoot.Href()
}

// RankAt returns the 1-based rank for the hot item at slice index i (v11
// `loop.index` in the rank loop).
func (p Page) RankAt(i int) int { return i + 1 }

// Render executes the default theme 文章/小说频道首页 template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
