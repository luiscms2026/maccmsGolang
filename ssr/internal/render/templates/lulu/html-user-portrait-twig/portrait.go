// Package portraittwig renders the lulu (噜噜视频) theme member avatar page
// (v11 GET /user/portrait → UserCenterPages::portrait(), theme/lulu/html/
// user/portrait.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-portrait-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/portrait.twig + widget/i18n.twig +
// widget/icon.twig + widget/member_avatar_ring.twig + widget/
// member_avatar_icon.twig, driven by app/web/controller/UserCenterPages.php:
// portrait()): the first screen — the mine-shell compact header (back-to-
// /user/info button, the 头像设置 page title, the theme toggle), the k-formcard
// (page title + 上传正方形图片效果最佳 desc + the member avatar ring + the
// multipart upload form with the file picker, reset-to-default action and the
// error tip) — is fully server-rendered and readable/navigable without
// JavaScript. When config user.portrait_status is false the upload form is
// replaced by the 头像上传已关闭 notice (v11 `portrait_status` guard), matching
// the D08 V07601 portrait_disabled contract at the page level.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08,
// same as the sibling lulu/user member shell):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so no model field
//     and no template emits one — a canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write either; render is stateless.
//
// Escaping contract (v11 portrait.twig + member_avatar_ring.twig):
//
//   - user.portrait_thumb / user.portrait are avatar URLs rendered through
//     v11's `img_url` filter. Per UserPortraitService, these two columns already
//     hold directly-usable absolute URLs, so `img_url` is a pass-through here;
//     the internal page API must supply the final resolved URL (and any
//     upload.mode / site.url rewrite) before handing the model over. The
//     renderer emits the URL through html/template's contextual URL escaping,
//     so an unsafe scheme (javascript:) is neutralised to #ZgotmplZ — matching
//     v11's auto-escape.
//   - page_title, the i18n helper texts and every other field are plain text and
//     are escaped contextually by html/template (text/attribute/URL).
//
// The member-avatar ring reproduces v11 widget/member_avatar_ring.twig +
// member_avatar_icon.twig: when the member has no custom portrait (empty, or
// the system-default `touxiang.png` marker), the Heroicons user placeholder SVG
// is shown and the <img> is emitted hidden; otherwise the placeholder is hidden
// and the resolved portrait is shown at 120×120. The same `touxiang.png` test
// drives the 恢复默认头像 reset-button visibility in the form.
//
// Out of scope / not wired here (progressive enhancement driven by JavaScript,
// intentionally absent so the first screen stays readable and navigable without
// JavaScript — deferred to the integrator/theme layer):
//
//   - the actual upload/reset (forms.js data-portrait-upload /
//     data-k-portrait-actions handlers hit POST/DELETE /api/user/portrait); the
//     <script src="js/forms.js" defer> from the v11 scripts block is not emitted
//     (no <script> in the first screen, matching the sibling slices);
//   - the htmx fragment branch (forms_htmx_boot.twig) — this slice always
//     renders the full standalone document shell, never the fragment;
//   - the theme toggle (data-k-theme-toggle) icon swap and the
//     data-k-portrait-fname filename echo are theme-JS concerns.
//
// The model re-declares the render half of the member avatar state (D08
// user.portrait / user.portrait_thumb + config user.portrait_status) instead of
// importing it, because the SSR module and the server module are separate Go
// modules; the integrator maps the page API's payload straight into PortraitPage.
package portraittwig

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed portrait.html
var portraitFS embed.FS

// portraitTmpl parses the embedded template; ParseFS names it by its base name
// ("portrait.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the lulu
// inline SVG icon renderer (widget/icon.twig).
var portraitTmpl = template.Must(template.New("portrait.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(portraitFS, "portrait.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// defaultLang is the v11 lang.default factory value (zh-Hans first).
const defaultLang = "zh-Hans"

// v11 i18n defaults (widget/i18n.twig, zh-Hans). The portrait page is
// single-language (zh-Hans) on first screen; the internal page API may override
// the helper texts via the corresponding Page fields for the other eight
// enabled languages.
const (
	// defaultPageTitle is v11 member_portrait (zh-Hans) "头像设置".
	defaultPageTitle = "头像设置"
	// defaultDescText is v11 member_portrait_d (zh-Hans) "上传正方形图片效果最佳。".
	defaultDescText = "上传正方形图片效果最佳。"
	// defaultPickText is v11 member_portrait_pick (zh-Hans) "选择图片".
	defaultPickText = "选择图片"
	// defaultEmptyText is v11 member_portrait_empty (zh-Hans) "未选择文件".
	defaultEmptyText = "未选择文件"
	// defaultResetText is v11 member_portrait_reset (zh-Hans) "恢复默认头像".
	defaultResetText = "恢复默认头像"
	// defaultOffText is v11 member_portrait_off (zh-Hans) "头像上传已关闭".
	defaultOffText = "头像上传已关闭"
	// defaultBackLabel is the v11 compact-bar back button aria-label/title
	// (portrait.twig hardcodes 返回上一层).
	defaultBackLabel = "返回上一层"
	// defaultThemeToggleLabel is the v11 compact-bar theme toggle label
	// (portrait.twig hardcodes 切换主题).
	defaultThemeToggleLabel = "切换主题"
)

// defaultPortraitMarker is the v11 system-default portrait filename token:
// any resolved portrait URL containing it is treated as "no custom portrait"
// (widget/member_avatar_ring.twig `_pic` and portrait.twig `_has_custom`).
const defaultPortraitMarker = "touxiang.png"

// Asset URLs from v11 portrait.twig's page_css block
// (asset('css/lulu-mine.css') and asset('css/lulu-user-info.css')).
const (
	mineCSS     = defaultAssetBase + "/css/lulu-mine.css?v=1797643200"
	userInfoCSS = defaultAssetBase + "/css/lulu-user-info.css?v=1797643300"
)

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// PortraitPage is the typed model for the lulu theme member avatar page first
// screen. Every field that reaches the browser is escaped contextually by
// html/template. It deliberately has no Canonical/Robots/alternates fields:
// member pages are outside url_rule and must never emit page.canonical
// (08-member.md E + G08).
type PortraitPage struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11 lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>; when empty DocTitle falls back
	// to "{PageTitle} - {SiteName}".
	Title string `json:"title,omitempty"`
	// Description is the optional SEO meta description (v11 widget/seo_meta.twig
	// site description fallback); empty omits the meta tag.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the page heading (v11 member_portrait); empty defaults to
	// "头像设置". It drives the compact-bar title, the h1 and the <title>
	// fallback.
	PageTitle string `json:"page_title,omitempty"`

	// PortraitStatus is config user.portrait_status (v11 portrait_status). When
	// false the upload form is suppressed and the 头像上传已关闭 notice renders,
	// matching the API-level portrait_disabled guard (D08 V07601).
	PortraitStatus bool `json:"portrait_status,omitempty"`

	// User is the signed-in member whose portrait is managed. The page is
	// login-gated by the integrator's guard before this render runs.
	User User `json:"user"`

	// The i18n helper texts, overridable per language by the internal page API;
	// empty values fall back to the zh-Hans defaults below.
	DescText  string `json:"desc_text,omitempty"`
	PickText  string `json:"pick_text,omitempty"`
	EmptyText string `json:"empty_text,omitempty"`
	ResetText string `json:"reset_text,omitempty"`
	OffText   string `json:"off_text,omitempty"`
}

// User is the member summary rendered by the portrait page (v11
// UserCenterPages::portrait() → profileService->summary(): id, name, portrait,
// portrait_thumb). Only the portrait-related fields are needed by this slice.
type User struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Portrait is the resolved avatar URL (v11 user.portrait).
	Portrait string `json:"portrait,omitempty"`
	// PortraitThumb is the resolved avatar thumb URL (v11 user.portrait_thumb);
	// it wins over Portrait when non-empty.
	PortraitThumb string `json:"portrait_thumb,omitempty"`
}

// DocTitle returns the document <title> (v11 portrait.twig title block
// `{{ _title }} - {{ _doc_site }}`): an explicit Title wins, otherwise
// "{PageTitle} - {SiteName}", otherwise PageTitle alone.
func (p PortraitPage) DocTitle() string {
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

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p PortraitPage) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// ResolvedPortrait returns the raw portrait (v11
// `user.portrait_thumb|default(user.portrait|default(”))`): PortraitThumb when
// non-empty, else Portrait, else "".
func (p PortraitPage) ResolvedPortrait() string {
	if p.User.PortraitThumb != "" {
		return p.User.PortraitThumb
	}
	return p.User.Portrait
}

// HasCustomPortrait reports whether the member has a custom portrait (v11
// `_has_custom = _portrait != ” and 'touxiang.png' not in _portrait`): a
// non-empty resolved portrait that is not the system-default marker. It drives
// both the member-avatar-ring img selection and the reset-button visibility.
func (p PortraitPage) HasCustomPortrait() bool {
	r := p.ResolvedPortrait()
	return r != "" && !strings.Contains(r, defaultPortraitMarker)
}

// CustomPortrait returns the trimmed avatar URL to render (v11 member_avatar_ring
// `_pic = (_raw != ” and 'touxiang.png' not in _raw) ? _raw : ”` where
// `_raw = portrait|trim`). Empty when there is no custom portrait.
func (p PortraitPage) CustomPortrait() string {
	r := strings.TrimSpace(p.ResolvedPortrait())
	if r == "" || strings.Contains(r, defaultPortraitMarker) {
		return ""
	}
	return r
}

// MineCSS returns the lulu-mine.css asset URL (v11 portrait.twig page_css).
func (PortraitPage) MineCSS() string { return mineCSS }

// UserInfoCSS returns the lulu-user-info.css asset URL (v11 portrait.twig
// page_css).
func (PortraitPage) UserInfoCSS() string { return userInfoCSS }

// Render executes the lulu theme member avatar page template into w. Defaults
// are applied to a local copy (language, page title and the i18n helper texts)
// so the embedded template can read fields directly without mutating the
// caller's Page.
func Render(w io.Writer, p PortraitPage) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.DescText == "" {
		p.DescText = defaultDescText
	}
	if p.PickText == "" {
		p.PickText = defaultPickText
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	if p.ResetText == "" {
		p.ResetText = defaultResetText
	}
	if p.OffText == "" {
		p.OffText = defaultOffText
	}
	return portraitTmpl.Execute(w, p)
}
