// Package vodplayer renders the lulu (噜噜视频) theme 独立播放器页 (Play/player,
// GET /vod/player/{id}/{sid}/{nid}) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 theme/lulu/html/vod/player.twig, which is a thin child of
// theme/lulu/html/_generic/detail.twig (it only sets
// `page_title = T.t('pt_vod_detail')` = "视频详情"). The generic detail
// template reads its item from `item|detail|art|manga|topic|actor|role|live|
// website` — not from `vod` — and Play::player()
// (app/web/controller/Play.php:165) passes the playData() payload whose entity
// key is `vod` (plus `source`/`episode`/`prev`/`next`/`player_aaaa`/`play_gate`,
// none of which the generic detail shell reads). Consequently the lulu
// standalone player page renders the generic detail's empty state: the "视频详情"
// title bar, the placeholder poster and the "视频详情" heading, with no player
// panel, no episode navigation and no play_gate panel in the first screen.
// This is v11's actual behavior and is reproduced here as-is (B02 按 v11 现状
// 复现), not a divergence: unlike the default theme's player.twig, the lulu
// player page carries no player markup — that markup (the standalone-player
// panel + 试看 overlay) exists only in theme/default/html/vod/player.twig and
// is therefore 未接线 (not wired) for the lulu theme.
//
// The document metadata (title/description/keywords/canonical/robots/
// alternates) is produced by the internal page API and is fully server-
// rendered; the description/keywords and the video.other social meta are read
// from the resolved vod (seo_meta.twig reads `vod`, even though the generic
// detail body does not). JSON-LD structured data is intentionally omitted:
// D05 domain note H.3 marks whether structured data must land this round as a
// pending author decision (same as the lulu vod_detail/down siblings).
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html only), so the internal page API must
// dispatch to Render by theme + page type — that wiring is pending integration
// (待联调).
//
// The route /vod/player/{id}/{sid}/{nid} has one sibling branch in v11 that is
// out of scope for this slice and is documented for parity only:
// vod/player_pwd.twig (play-password gate, which extends _generic/list.twig
// and therefore renders an empty "视频" list shell — no password form). It is
// a separate surface task and is not rendered here.
package vodplayer

import (
	"embed"
	"html/template"
	"io"
)

//go:embed player.html
var playerFS embed.FS

// playerTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "player.html" is the name the internal
// page API must put in page.Model.Template once the render embed glob includes
// templates/lulu/html-vod-player-twig/*.html.
var playerTmpl = template.Must(template.ParseFS(playerFS, "player.html"))

const (
	// DefaultLang is the v11 lang.default factory value (zh-Hans first).
	DefaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_vod_detail (zh-Hans) "视频详情", the
	// title-bar and empty-item heading fallback (player.twig page_title).
	defaultPageTitle = "视频详情"
	// PlaceholderPoster is the v11 built-in lulu placeholder poster asset
	// (asset('images/placeholder/poster-1.svg')).
	PlaceholderPoster = "/theme/lulu/asset/images/placeholder/poster-1.svg"
)

// Page is the typed model for the lulu standalone player page first screen.
// Every field that reaches the browser is escaped contextually by html/template.
// The resolved SEO fields and the vod row are produced by the internal page API
// before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the site.name used as the <title> suffix fallback
	// (v11 _doc_site: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 seo_ai.title). When empty,
	// DocumentTitle falls back to "视频详情 - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, pre-resolved by the
	// D05 url_rule service to /play/{id}/{sid}/{nid} for the OK branch and
	// /vod/player/{id}/{sid}/{nid} for the password branch).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (optional; v11 lulu does not force
	// noindex on this page, unlike the default theme).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar and empty-item heading text (v11 page_title
	// = T.t('pt_vod_detail') = "视频详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Vod is the resolved vod row. The generic detail body does not render it
	// (v11 _generic/detail.twig reads item/detail/…, not vod), but it drives
	// the video.other social meta (og:title / og:image) exactly like
	// seo_meta.twig reads vod.name / vod.pic.
	Vod Vod `json:"vod"`

	// Error is an optional whole-page error state (role=alert) that replaces
	// the normal empty-state shell. The shared SSR handler's own 4xx/5xx error
	// page is separate; this field is for a page the internal API resolves but
	// cannot render (for example a transient dependency failure).
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the resolved vod row consumed by seo_meta.twig for this page. Only
// the fields the page metadata actually reads are kept.
type Vod struct {
	// ID is the vod id (v11 vod.id), carried for the wire contract.
	ID int64 `json:"id"`
	// Name is the vod title (v11 vod.name), used for og:title / twitter:title.
	Name string `json:"name,omitempty"`
	// Pic is the poster (v11 vod.pic), used for og:image / twitter:image.
	Pic string `json:"pic,omitempty"`
	// PicThumb is the poster thumbnail fallback (v11 vod.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
}

// DocumentTitle returns the document <title>: the explicit Title (seo_ai.title)
// when set, otherwise "视频详情 - {site}" (v11 _generic/detail.twig title block
// with an empty item), falling back to the bare "视频详情".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	bar := p.BarTitle()
	if p.SiteName != "" {
		return bar + " - " + p.SiteName
	}
	return bar
}

// BarTitle returns the page title-bar and empty-item heading text (v11
// page_title), defaulting to "视频详情".
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// HasError reports whether the whole-page error state should render instead of
// the normal empty-state shell.
func (p Page) HasError() bool { return p.Error != "" }

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) rendered by the empty-item cover.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// Poster returns the vod poster URL for the social meta: pic, else pic_thumb,
// else "" (seo_meta.twig reads pic; pic_thumb is kept as the sibling lulu
// packages' fallback).
func (v Vod) Poster() string {
	if v.Pic != "" {
		return v.Pic
	}
	return v.PicThumb
}

// Render executes the lulu standalone player page template into w. The
// language default is applied to a local copy so the embedded template can
// read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
	}
	return playerTmpl.Execute(w, p)
}
