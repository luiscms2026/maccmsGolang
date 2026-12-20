// Package artindex renders the lulu (噜噜视频) theme article/novel channel
// home page (小说频道首页, GET /art and GET /:lang/art, v11 Art::index,
// theme/lulu/html/art/index.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed channel
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/art/index.twig (+ art/_novel_card.twig): the
// first screen — the document shell (title = `{_an|page_title} - _doc_site`,
// SEO meta, canonical, hreflang alternates, the lulu-novels.css page_css), the
// 最近更新 rail, the 热门小说 rail and the per-category rails, each with its
// server-rendered novel card grid, plus the bottom tabbar with the 小说/漫画
// tab active — is fully server-rendered and readable/navigable without
// JavaScript. The three v11 companion components are handled as follows:
//
//   - art/_novel_card.twig → reproduced one-for-one by the Card model and the
//     card markup (cover, status badge, name, first-class meta line and
//     latest-chapter line). The card wrapper <div> with data-layout-index and
//     the eager/lazy loading live in the page body exactly as v11 index.twig
//     emits them (loop.index0 / loop.index <= 8).
//   - art/_popup_ad.twig → intentionally absent: it renders an ad slot driven
//     by ads_visible()/ad_slot_rows('弹窗广告') plus a JS-only close button, so
//     it is neither no-JS-readable nor owned by this slice's data flow.
//   - art/_novel_softnav.twig → intentionally absent: it is a pure <script>
//     (htmx/soft-nav progressive enhancement), so it cannot appear in a
//     JavaScript-free first screen.
//
// Escaping contract (v11 art/index.twig + _novel_card.twig): every card field
// (name, remarks, latest_chapter, meta) and every rail/href reaches the
// browser through html/template's contextual escaping (text/attribute/URL).
// There is no `|raw` field on this page — v11 renders the whole page via
// auto-escape — so no model field is trusted HTML. Unsafe URL schemes in a
// card link are neutralised by html/template (rendered as "#ZgotmplZ"), exactly
// matching the no-open-redirect behaviour v11 gets from the url_art() output.
// The `onerror` image fallback handler from _novel_card.twig is omitted: it is
// JS-only progressive enhancement and the no-pic placeholder is already
// server-rendered by Card.CoverSrc.
//
// Card links follow v11 _novel_card.twig: a resolved URL wins; otherwise an id
// links to url_art(id) (the default url_rule /art/{id}.html); a card with
// neither URL nor id falls back to "#". Because this slice cannot reach the
// server-side url_rule engine, the fallback uses the v11 factory-default art
// rule; when a site overrides url_rule the internal page API must pre-resolve
// Card.URL (the fallback only applies when URL is empty).
//
// The "更多" links follow v11 art/index.twig: the hot rail is hardcoded to
// /art/show?order=hits_week; a category rail uses its pre-resolved MoreHref,
// otherwise url_type({en}) (the default url_rule /type/{en}.html), otherwise
// /art/show?tid={id}.
//
// The card grid reuses the v11 art list-item shape one-for-one (id, name,
// pic, pic_thumb, remarks, latest_chapter), so the integrator can map an
// ArtPublicService::list item straight into Card; meta is the v11
// classes[0]||class value, pre-resolved by the page API and shown only for
// category-rail cards (ShowMeta=true). v11 loads the first 8 latest cards
// eagerly and the rest lazily; hot and type rails are always lazy.
//
// The model re-declares the render half of the server-side art list model
// (server/service/catalog/art public list: id/name/pic/pic_thumb/remarks/
// latest_chapter/classes/class) instead of importing it, because the SSR
// module and the server module are separate Go modules; the integrator maps
// the page API's art/index payload straight into Page/Card/TypeSection.
package artindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

// indexTmpl parses the embedded template; ParseFS names it by its base name
// ("index.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset. The novel-card no-pic
// placeholder image lives under this prefix; the page API should emit the same
// server-resolved path, this constant is the built-in fallback.
const defaultAssetBase = "/theme/lulu/asset"

// novelCSS is the v11 built-in lulu novels stylesheet URL (art/index.twig
// page_css block and data-k-novel-css attribute:
// asset('css/lulu-novels.css')?v=1795200200).
const novelCSS = defaultAssetBase + "/css/lulu-novels.css?v=1795200200"

// placeholderArt is the novel-card no-pic placeholder asset (v11 _ph for the
// art module: images/placeholder/novel-cover.svg).
const placeholderArt = defaultAssetBase + "/images/placeholder/novel-cover.svg"

// Zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "文章" // v11 i18n pt_art (zh-Hans)
	defaultEmptyName = "未命名小说"
)

// hotMoreHref is the v11-hardcoded 热门小说 "更多" link (art/index.twig).
const hotMoreHref = "/art/show?order=hits_week"

// Page is the typed model for the lulu article/novel channel home first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// SiteName/ArtName/Description/Keywords/Canonical/Robots/Favicon/Alternates
// and each Card.URL / Card.Meta / TypeSection.MoreHref are resolved by the
// internal page API before rendering (the SSR process never talks to business
// storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// ArtName is the SEO article name (v11 _an = theme('seos').arti_name
	// fallback maccms.seo.art.name); when empty the title falls back to
	// PageTitle.
	ArtName string `json:"art_name,omitempty"`
	// PageTitle is the title fallback (v11 pt_art, zh-Hans "文章"); empty
	// defaults to "文章".
	PageTitle string `json:"page_title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates). A
	// single-language site renders none.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Latest is the 最近更新 rail (v11 latest_items, order=time).
	Latest []Card `json:"latest,omitempty"`
	// Hot is the 热门小说 rail (v11 hot_items, order=hits_week).
	Hot []Card `json:"hot,omitempty"`
	// Types are the per-category rails (v11 type_items, each with its latest
	// items, order=time).
	Types []TypeSection `json:"types,omitempty"`

	// LiveEnabled controls the 直播 entry in the bottom tabbar (issue #2322).
	// A nil pointer means "not configured" and, matching the Twig guard
	// "lulu_live_enabled is not defined or lulu_live_enabled", the entry is
	// shown.
	LiveEnabled *bool `json:"live_enabled,omitempty"`
}

// Card is one novel card (v11 art/_novel_card.twig). It reuses the v11 art
// list-item shape one-for-one (id/name/pic/pic_thumb/remarks/latest_chapter),
// plus the pre-resolved URL, the first-class meta label and the show-meta
// render option.
type Card struct {
	// ID is the content id used to derive the link when URL is empty.
	ID int64 `json:"id,omitempty"`
	// Name is the novel name (v11 item.name).
	Name string `json:"name,omitempty"`
	// URL is the pre-resolved detail link (v11 url_art(id)); it always wins
	// over the id derivation.
	URL string `json:"url,omitempty"`
	// Pic is the cover image (v11 item.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback, preferred over Pic (v11
	// pic_thumb|pic).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the status badge (v11 item.remarks).
	Remarks string `json:"remarks,omitempty"`
	// LatestChapter is the latest-chapter line (v11 item.latest_chapter).
	LatestChapter string `json:"latest_chapter,omitempty"`
	// Meta is the first class/category label (v11 classes[0] fallback
	// item.class), pre-resolved by the page API and rendered only when
	// ShowMeta is set.
	Meta string `json:"meta,omitempty"`
	// ShowMeta renders the meta line (v11 show_meta: true, used only by the
	// per-category rails).
	ShowMeta bool `json:"show_meta,omitempty"`
}

// TypeSection is one per-category rail (v11 type_items entry).
type TypeSection struct {
	// ID is the category id (v11 t.id), used by the /art/show?tid= fallback.
	ID int64 `json:"id,omitempty"`
	// En is the category alias (v11 t.en), used by the url_type fallback.
	En string `json:"en,omitempty"`
	// Name is the category display name (v11 t.name).
	Name string `json:"name,omitempty"`
	// MoreHref is the pre-resolved "更多" link (v11 url_type({en})); when
	// empty TypeMoreHref derives it from En/ID.
	MoreHref string `json:"more_href,omitempty"`
	// Items are the category's latest novels (v11 t.items).
	Items []Card `json:"items,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// DocTitle builds the document <title> (v11 "{_an|page_title} - {_doc_site}").
// The SEO art name (ArtName) wins; otherwise the page title (PageTitle,
// default "文章") is joined with SiteName. v11 always emits the " - "
// separator, even when the site name is empty.
func (p Page) DocTitle() string {
	seed := p.ArtName
	if seed == "" {
		seed = p.PageTitle
		if seed == "" {
			seed = defaultPageTitle
		}
	}
	return seed + " - " + p.SiteName
}

// NovelCSS returns the lulu-novels.css asset URL (v11 index.twig page_css
// block and data-k-novel-css attribute).
func (Page) NovelCSS() string { return novelCSS }

// CardLoading returns the <img> loading attribute (v11 index.twig latest rail
// `loop.index <= 8 ? 'eager' : 'lazy'`): the first 8 latest cards load eagerly,
// the rest lazily. Hot and type rails hardcode "lazy" in the template.
func (Page) CardLoading(i int) string {
	if i < 8 {
		return "eager"
	}
	return "lazy"
}

// DisplayName returns the card display name (v11: the name, or 未命名小说
// when empty).
func (c Card) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return defaultEmptyName
}

// CoverSrc returns the <img> src: the trimmed pic_thumb|pic, or the novel
// placeholder on a "no pic" sentinel (v11 _src/_is_nopic). v11 always renders
// an <img> for a card, so this never returns an empty string.
func (c Card) CoverSrc() string {
	pic := strings.TrimSpace(c.PicThumb)
	if pic == "" {
		pic = strings.TrimSpace(c.Pic)
	}
	if isNoPic(pic) {
		return placeholderArt
	}
	return pic
}

// Href returns the card link (v11 _novel_card.twig _href): a resolved URL
// wins; otherwise an id links to url_art(id) (the default url_rule
// /art/{id}.html); a card with neither URL nor id falls back to "#".
func (c Card) Href() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return "/art/" + strconv.FormatInt(c.ID, 10) + ".html"
	}
	return "#"
}

// TypeMoreHref returns the category "更多" link (v11 art/index.twig): a
// pre-resolved MoreHref wins; otherwise an en alias links to url_type({en})
// (the default url_rule /type/{en}.html); otherwise an id links to
// /art/show?tid={id}.
func (p Page) TypeMoreHref(s TypeSection) string {
	if s.MoreHref != "" {
		return s.MoreHref
	}
	if s.En != "" {
		return "/type/" + s.En + ".html"
	}
	if s.ID > 0 {
		return "/art/show?tid=" + strconv.FormatInt(s.ID, 10)
	}
	return "/art/show"
}

// HotMoreHref returns the hardcoded 热门小说 "更多" link (v11 art/index.twig).
func (p Page) HotMoreHref() string { return hotMoreHref }

// LiveShown reports whether the 直播 tabbar entry must be rendered. A nil
// LiveEnabled means "not configured" and defaults to shown, matching the v11
// live_enabled default of true.
func (p Page) LiveShown() bool {
	return p.LiveEnabled == nil || *p.LiveEnabled
}

// LiveOn returns a non-nil pointer to true (直播 entry shown).
func LiveOn() *bool { b := true; return &b }

// LiveOff returns a non-nil pointer to false (直播 entry hidden).
func LiveOff() *bool { b := false; return &b }

// isNoPic reports whether pic is empty or a "no pic" sentinel (v11 _is_nopic):
// empty, containing "[db:", or a filename of nopic / no_pic (optionally with a
// dot extension).
func isNoPic(pic string) bool {
	trim := strings.TrimSpace(pic)
	lc := strings.ToLower(trim)
	if trim == "" || strings.Contains(lc, "[db:") {
		return true
	}
	name := strings.ReplaceAll(lc, "\\", "/")
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name == "nopic" || name == "no_pic" ||
		strings.HasPrefix(name, "nopic.") || strings.HasPrefix(name, "no_pic.")
}

// Render executes the lulu article/novel channel home template into w.
// Defaults are applied to a local copy (language and page title) so the
// embedded template can read fields directly without mutating the caller's
// Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return indexTmpl.Execute(w, p)
}
