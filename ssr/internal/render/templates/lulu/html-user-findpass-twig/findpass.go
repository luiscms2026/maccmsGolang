// Package findpass renders the lulu (噜噜视频) theme 找回密码 (find-password)
// page shell — the JavaScript-free first screen of GET /user/findpass, the
// guest-allowed password-recovery form (v11 `UserAuthPage::findpass()` →
// `ThemeRenderer::render('user/findpass', baseEnvelope())`,
// `theme/lulu/html/user/findpass.twig`) — as an independent Go html/template
// page with a same-package callable render entrypoint.
//
// It is a self-contained feature slice, like the sibling lulu `html-art-read-twig`
// and `html-art-detail_pwd-twig` packages: it owns the typed page model, the
// embedded html/template set and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/findpass.twig, driven by
// app/web/controller/UserAuthPage.php:144-146): the first screen — the
// document shell (title = `T.t('findpass_title', lang) - _doc_site`, the SEO
// description/keywords from the base seo_meta.twig site fallback), the
// k-auth-gate panel (title `findpass_title`, description `findpass_desc`, the
// 关闭 close link with the inline close icon) and the 找回密码 form (五个字段
// 登录账号/密保问题/密保答案/新密码×2, the submit button and the 返回登录
// ghost button) — is fully server-rendered and readable without JavaScript.
// The form POST itself, the graphic-captcha row and the error/redirect flow are
// progressive enhancement driven by JavaScript (data-k-findpass-form) and are
// intentionally absent here so the first screen stays readable and navigable
// without JS — see the 待联调 list below.
//
// Escaping contract (v11 findpass.twig):
//
//   - SiteName, Title, Description and Keywords are plain text and are escaped
//     contextually by html/template (text/attribute/URL), matching v11's
//     auto-escape. The fixed i18n labels and the close-icon SVG are trusted,
//     static strings embedded verbatim (v11 `T.t(key, lang)` zh-Hans values and
//     `widget/icon.twig` with `{name: 'close', size: 18}`).
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:23-28), so this model
//     has no Canonical field and the template renders none — a canonical URL is
//     structurally impossible. Acceptance G08: GET /user/findpass renders with
//     no page.canonical.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController and its subclasses never call PageCacheGate
//     (opt-in), so the page is per-identity and structurally uncacheable
//     (page-matrix.tsv marks lulu /user/findpass 会员态/私有). This package
//     performs no cache read/write either; render is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//
//  1. 页面守卫：v11 `UserAuthPage::findpass()` 不判断登录态（游客/登录会员
//     都渲染同一个壳，`guestAllowedActions` 里 findpass 无条件放行），所以本
//     页壳不区分游客/会员分支；登录/注册页"已登录跳会员中心"的守卫与本页
//     无关，由整合人在 SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/lulu/html-user-findpass-twig/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部
//     页面 API 直接调用本包的 Render。
//  3. 表单提交、图形验证码、错误提示与跳转是 JS 渐进增强：v11 由
//     data-k-findpass-form 拦截后以 JSON 调 `POST /api/auth/find-password`
//     （V07060，字段 name/question/answer/password/password2/captcha_id/
//     captcha_code，恒需图形码）。该 API 已在
//     server/api/v1/member/findpassword 实现，但本页壳不渲染验证码行（v11
//     findpass.twig 同样不含验证码，由 JS 动态注入），需整合人接上前台主题
//     脚本。表单的 `action="/user/findpass"` 是 v11 遗留 POST 兜底
//     （UserLegacyPost，Go SSR 已"排除旧入口"），仅作无 JS 时的语义占位。
package findpass

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants (theme/lulu/html/widget/i18n.twig).
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultTitle is v11 i18n findpass_title (zh-Hans) "找回密码", the document
	// <title> prefix and the k-auth-panel heading.
	defaultTitle = "找回密码"
	// defaultDesc is v11 i18n findpass_desc (zh-Hans).
	defaultDesc = "填写账号与密保信息以重置密码。"
	// defaultUserPh is v11 i18n findpass_user_ph (zh-Hans) "登录账号".
	defaultUserPh = "登录账号"
	// defaultQuestionPh is v11 i18n findpass_q_ph (zh-Hans) "密保问题".
	defaultQuestionPh = "密保问题"
	// defaultAnswerPh is v11 i18n findpass_a_ph (zh-Hans) "密保答案".
	defaultAnswerPh = "密保答案"
	// defaultPasswordPh is v11 i18n findpass_pwd_ph (zh-Hans) "新密码，至少 8 位".
	defaultPasswordPh = "新密码，至少 8 位"
	// defaultPassword2Ph is v11 i18n findpass_pwd2_ph (zh-Hans) "确认新密码".
	defaultPassword2Ph = "确认新密码"
	// defaultGo is v11 i18n findpass_go (zh-Hans) "立即找回".
	defaultGo = "立即找回"
	// defaultToLogin is v11 i18n findpass_to_login (zh-Hans) "返回登录".
	defaultToLogin = "返回登录"
	// defaultClose is v11 i18n close (zh-Hans) "关闭", the close link aria-label.
	defaultClose = "关闭"
)

//go:embed findpass.html
var findpassFS embed.FS

// findpassTmpl parses the embedded template; ParseFS names it by its base name
// ("findpass.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var findpassTmpl = template.Must(template.ParseFS(findpassFS, "findpass.html"))

// Page is the typed model for the lulu theme find-password first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords) are produced by the
// internal page API before rendering (the SSR process never talks to business
// storage). It deliberately has no Canonical/Robots/alternates fields: member
// pages are outside url_rule and must never emit page.canonical (08-member.md
// E + G08). Lulu member pages also emit no robots meta (base.twig seo_meta only
// emits description/keywords and there is no robots tag for these pages).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "{findpass_title} - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig site keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle builds the document <title> (v11 findpass.twig title block:
// `{findpass_title} - {_doc_site}`). An explicit Title wins; otherwise the
// i18n findpass_title is joined with SiteName; empty components are omitted so
// a missing site name never leaves a dangling separator.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultTitle + " - " + p.SiteName
	}
	return defaultTitle
}

// Render executes the lulu theme find-password template into w. The empty Lang
// default is applied to a local copy so the embedded template reads it directly
// without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return findpassTmpl.Execute(w, p)
}
