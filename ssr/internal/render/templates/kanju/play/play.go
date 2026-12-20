// Package play renders the kanju (看剧) theme 独立播放器页 (Play/player,
// GET /vod/player/{id}/{sid}/{nid}) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 theme/kanju/html/vod/player.twig, which is a thin child of
// theme/kanju/html/_generic/detail.twig (it only sets
// `page_title = T.t('pt_vod_detail')` = "视频详情"). The generic detail
// template reads its item from `item|detail|art|manga|topic|actor|role|live|
// website` — not from `vod` — and Play::player()
// (app/web/controller/Play.php:165) passes the playData() payload whose entity
// key is `vod` (plus `source`/`episode`/`prev`/`next`/`player_aaaa`/`play_gate`,
// none of which the generic detail shell reads). Consequently the kanju
// standalone player page renders the generic detail's empty state: the
// "视频详情" title bar, the placeholder poster and the "视频详情" heading, with
// no player panel, no episode navigation and no play_gate panel in the first
// screen. This is v11's actual behavior and is reproduced here as-is (B02 按
// v11 现状复现), not a divergence: unlike the default theme's player.twig, the
// kanju player page carries no player markup — that markup (MacPlayer config,
// trysee overlay, episode switch) exists only in theme/default/html/vod/ and
// is therefore 未接线 (not wired) for the kanju theme, exactly like the lulu
// Play/player slice (F00052) and the lulu Down/downer slice (F00058).
//
// The document metadata (title/description/keywords/canonical/robots/
// alternates) is produced by the internal page API and is fully server-
// rendered. The kanju theme's seo_meta.twig emits only the keywords and
// description meta (unlike the lulu theme, whose seo_meta.twig also emits the
// Open Graph / Twitter social card), so this slice deliberately emits no
// og:/twitter: social meta and no JSON-LD — faithful to theme/kanju.
//
// Faithful adaptation for the no-JS first screen: v11 _generic/detail.twig's
// back href is `javascript:history.back()`; the first screen instead renders
// the server-side vod channel list /vod (the same adaptation kanju actor_detail
// makes with /actor and kanju live_detail with /live).
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html only), so the internal page API must
// dispatch to Render by theme + page type — that wiring is pending integration
// (待联调).
//
// 待联调 (pending wiring, 未改动公共文件，需整合人串行接线):
//  1. render.Render 的 embed 通配 (internal/render/render.go 中
//     `//go:embed templates/*.html`) 不递归 templates/kanju/play/*.html，因此
//     本模板尚未进入受信模板集，render.Render 以 "play.html" 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题 /vod/player/{id}/{sid}/{nid} 命中
//     "miss" 时返回 template: "play.html"（与 render 的 ParseFS 基名一致）并
//     携带本包 Page 的 wire 形状。
//  3. 占位海报资产 URL（/theme/kanju/images/placeholder/poster-1.svg）依赖
//     主题包解析；本切片按既有 kanju 页面口径使用稳定静态路径。
//
// The route /vod/player/{id}/{sid}/{nid} has two sibling branches in v11 that
// are out of scope for this slice and are documented for parity only:
// vod/copyright.twig (copyright notice, PHASE_PLAYER) and vod/player_pwd.twig
// (content/play password gate, which extends _generic/list.twig and therefore
// renders an empty "视频" list shell — no password form). They are separate
// surface tasks and are not rendered here.
package play

import (
	"embed"
	"html/template"
	"io"
)

//go:embed play.html
var playFS embed.FS

// playTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "play.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/play/*.html.
var playTmpl = template.Must(template.ParseFS(playFS, "play.html"))

// Defaults mirroring the v11 kanju zh-Hans i18n labels (widget/i18n.twig) and
// the factory url_rule shapes. The page matrix currently only enables zh-Hans,
// so the fixed labels are faithful; a Lang field is still carried on the model
// for the <html lang> attribute.
const (
	// DefaultLang is the v11 lang.default factory value (zh-Hans first).
	DefaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_vod_detail (zh-Hans) "视频详情", the
	// title-bar and empty-item heading fallback (player.twig page_title).
	defaultPageTitle = "视频详情"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') — the back link
	// aria-label.
	DefaultBackLabel = "返回"
	// DefaultBackHref is the no-JS adaptation of the v11
	// `javascript:history.back()` back target for the player page: the vod
	// channel list /vod (the same module-list adaptation kanju actor_detail
	// makes with /actor).
	DefaultBackHref = "/vod"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when the empty item renders (v11
	// asset('images/placeholder/poster-1.svg')).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju standalone player page first screen.
// Every field that reaches the browser is escaped contextually by html/template.
// The resolved SEO fields are produced by the internal page API before
// rendering (the SSR process never talks to business storage); the player page
// itself renders the empty generic-detail shell, so the model carries only the
// resolved metadata plus the page-bar title and an optional whole-page error.
type Page struct {
	// SiteName is the site.name used as the <title> suffix fallback
	// (v11 _generic/detail.twig title block `{{ _title }} - {{ site.name }}`).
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
	// Robots is the robots meta directive (optional; v11 kanju does not force
	// noindex on this page).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the title-bar and empty-item heading text (v11 page_title
	// = T.t('pt_vod_detail') = "视频详情" in zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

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

// DocumentTitle returns the document <title>: the explicit Title when set,
// otherwise "视频详情 - {site}" (v11 _generic/detail.twig title block with an
// empty item), falling back to the bare "视频详情".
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

// BackHref returns the back link target: the no-JS adaptation (/vod) of the
// v11 `javascript:history.back()` back target.
func (Page) BackHref() string { return DefaultBackHref }

// BackLabelOr returns the back link aria-label (page_back = "返回").
func (Page) BackLabelOr() string { return DefaultBackLabel }

// PosterPlaceholder returns the placeholder poster asset URL (v11 asset() for
// poster-1.svg) rendered by the empty-item cover.
func (Page) PosterPlaceholder() string { return PlaceholderPoster }

// Render executes the kanju standalone player page template into w. The
// language default is applied to a local copy so the embedded template can
// read it directly.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
	}
	return playTmpl.Execute(w, p)
}
