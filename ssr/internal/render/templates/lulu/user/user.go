// Package user renders the lulu (噜噜视频) theme member-center page shells —
// the JavaScript-free first screens of GET /user/index (游客/guest branch),
// GET /user/login and the login-gated GET /user/info — as independent Go
// html/template pages with a same-package callable render entrypoint per page.
//
// It is a self-contained feature slice, like the sibling lulu home package: it
// owns the typed page models, the embedded html/template set and the three
// render entrypoints. It is not wired into the shared render package
// (render.Render drives the minimal page.Model against templates/*.html and
// its embed glob does not recurse into templates/lulu/user/*), so the internal
// page API must render these three pages through this package directly — that
// wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model, and it reuses the existing
// page.Item list model for the /user/index shortcut rails.
//
// Faithful to v11 (theme/lulu/html/user/index.twig + login.twig + info.twig +
// _auth_gate.twig, driven by app/web/controller/UserInfo.php and
// UserAuthPage.php): the first screen — document shell, title, the
// /user/index 游客 (未登录/去登录/登录后同步余额…) vs 会员 (已登录/会员组/
// ID/钱包/快捷入口) branch, the /user/login form and the /user/info profile
// sheet — is fully server-rendered. The v11 theme toggle, auth dialog openers
// (data-k-auth-open), profile/edit submit and OAuth authorize handshake are
// progressive enhancement driven by JavaScript and are intentionally absent
// here so the first screen stays readable and navigable without JS.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so no model here
//     has a Canonical field and no template renders one — a canonical URL is
//     structurally impossible. Acceptance G08: GET /user/index 游客分支 renders
//     with no page.canonical.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the pages are
//     per-user and structurally uncacheable. This package performs no cache
//     read/write either; render is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/info 等受保护页 302 到 /user/login
//     （v11 MemberPageGuard::LOGIN_PATH），以及 /user/login 已登录跳会员中心
//     首页 —— 不在本切片（页壳渲染），由整合人在 SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/lulu/user/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让
//     内部页面 API 直接调用本包的 RenderIndex/RenderLogin/RenderInfo。
//  3. 登录/注册提交、验证码、OAuth 授权握手、主题切换与资料保存是 JS 渐进
//     增强，需要整合人接上前台内部 API 与主题脚本。
package user

import (
	"embed"
	"fmt"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed index.html login.html info.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "index.html", "login.html", "info.html"))

// Default page headings (v11 i18n.twig, zh-Hans) used when PageTitle is empty.
const (
	defaultLang       = "zh-Hans"
	defaultIndexTitle = "我的"   // v11 nav_mine
	defaultLoginTitle = "登录"   // v11 pt_login
	defaultInfoTitle  = "资料设置" // v11 member_info
)

// Envelope is the shared member-center page envelope. It deliberately has no
// Canonical/Robots/alternates fields: member pages are outside url_rule and
// must never emit page.canonical (08-member.md E + G08). Lulu member pages
// also emit no robots meta (base.twig seo_meta only emits description/keywords
// and there is no robots tag for these pages). Every field that reaches the
// browser is escaped contextually by html/template.
type Envelope struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "{PageTitle} - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
}

// langAttr returns the html lang attribute value, defaulting to zh-Hans.
func (e Envelope) langAttr() string {
	if e.Lang != "" {
		return e.Lang
	}
	return defaultLang
}

// docTitle builds the document <title> (v11 "{page_title} - {site_name}").
// An explicit Title wins; otherwise the page heading is joined with SiteName.
func (e Envelope) docTitle(pageTitle, defaultTitle string) string {
	if e.Title != "" {
		return e.Title
	}
	pt := pageTitle
	if pt == "" {
		pt = defaultTitle
	}
	if e.SiteName != "" {
		return pt + " - " + e.SiteName
	}
	return pt
}

// User is the logged-in member summary rendered by the /user/index account
// overview and the /user/info profile sheet. Its shape mirrors the v11 user
// envelope built by UserInfo::render() + UserProfileService::summary()
// (id/name/nick_name/qq/question + points/group_id/group_name/vip_end_at/
// portrait). Every field reaches the browser via html/template contextual
// escaping.
type User struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	NickName string `json:"nick_name,omitempty"`
	QQ       string `json:"qq,omitempty"`
	Question string `json:"question,omitempty"`

	// Points is the 金币 balance (v11 user.points, D18 台账, rendered raw).
	Points int64 `json:"points,omitempty"`
	// GroupID is the primary member group (v11 user_group_map sort=0); free
	// groups are 1/2, paid groups are >=3.
	GroupID int `json:"group_id,omitempty"`
	// GroupName is the resolved primary group display name.
	GroupName string `json:"group_name,omitempty"`
	// VipEndAt is the paid-group expiry (v11 user.vip_end_at, resolved by the
	// internal page API into display form, e.g. "2026-12-31").
	VipEndAt string `json:"vip_end_at,omitempty"`
	// VipActive is the resolved "vip_end_at > now" verdict (v11 index.twig
	// _vip_active); false renders the 开通会员 copy.
	VipActive bool `json:"vip_active,omitempty"`
	// Portrait is the resolved avatar thumb (v11 portrait_thumb fallback
	// portrait); empty renders no avatar image.
	Portrait string `json:"portrait,omitempty"`
}

// DisplayName resolves the member display name exactly like v11 index.twig:
// nick_name, then name, then "用户{id}" for a member, else "未登录".
func (u User) DisplayName() string {
	if u.NickName != "" {
		return u.NickName
	}
	if u.Name != "" {
		return u.Name
	}
	if u.ID > 0 {
		return fmt.Sprintf("用户%d", u.ID)
	}
	return "未登录"
}

// GroupLabel resolves the group display name, falling back to v11's literal
// 普通会员 default.
func (u User) GroupLabel() string {
	if u.GroupName != "" {
		return u.GroupName
	}
	return "普通会员"
}

// ExpireLabel resolves the 到期 stat: active VIP shows VipEndAt, otherwise
// v11 member_vip_not_open (未开通).
func (u User) ExpireLabel() string {
	if u.VipActive {
		return u.VipEndAt
	}
	return "未开通"
}

// IndexPage renders GET /user/index. The page is reachable by guests: when
// User is nil the template renders the 游客 branch (未登录/去登录/登录后同步
// 余额、记录与账号设置), otherwise the account overview. It has no Canonical
// field — see the package doc.
type IndexPage struct {
	Envelope
	// PageTitle is the in-page heading; empty defaults to "我的".
	PageTitle string `json:"page_title,omitempty"`
	// User is the logged-in member; nil renders the 游客 branch.
	User *User `json:"user,omitempty"`
	// Shortcuts are the 快捷入口 rails (观看记录/我的收藏/搜索记录/热播排行).
	// They reuse the existing page.Item list model (Title=label, URL=href).
	// Empty renders the no-shortcut placeholder.
	Shortcuts []page.Item `json:"shortcuts,omitempty"`
}

// DocTitle builds the document <title> for the /user/index shell.
func (p IndexPage) DocTitle() string { return p.Envelope.docTitle(p.PageTitle, defaultIndexTitle) }

// LangAttr returns the html lang attribute value.
func (p IndexPage) LangAttr() string { return p.Envelope.langAttr() }

// VipActive reports whether a signed-in member has an active VIP; guests and
// inactive members resolve to false (v11 index.twig _vip_active).
func (p IndexPage) VipActive() bool { return p.User != nil && p.User.VipActive }

// VipEndAt returns the active VIP expiry for the membership copy; empty for
// guests and inactive members.
func (p IndexPage) VipEndAt() string {
	if p.User == nil || !p.User.VipActive {
		return ""
	}
	return p.User.VipEndAt
}

// Portrait returns the avatar thumb src for the account header; empty for
// guests and members without a portrait.
func (p IndexPage) Portrait() string {
	if p.User == nil {
		return ""
	}
	return p.User.Portrait
}

// LoginPage renders GET /user/login. It is a JS-free first screen: the login
// form fields render server-side with a real POST action to /api/auth/login,
// the optional third-party login block is omitted when no provider is
// configured, and the page is never cached. It has no Canonical field — see
// the package doc.
type LoginPage struct {
	Envelope
	// PageTitle is the in-page heading; empty defaults to "登录".
	PageTitle string `json:"page_title,omitempty"`

	// InviteCode prefills the optional invite-code input (v11 ?invite_code/?uid).
	InviteCode string `json:"invite_code,omitempty"`
	// OAuthError is the third-party callback failure message (v11 issue #576);
	// empty omits the error tip.
	OAuthError string `json:"oauth_error,omitempty"`
	// OAuthProviders are the configured third-party providers; empty omits the
	// whole 第三方登录 block (v11 oauth_providers).
	OAuthProviders []OAuthProvider `json:"oauth_providers,omitempty"`
}

// OAuthProvider is one third-party login entry. Code is the provider slug used
// in the authorize URL (GET /api/oauth/{code}/authorize); Name is the display
// label.
type OAuthProvider struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// DocTitle builds the document <title> for the /user/login shell.
func (p LoginPage) DocTitle() string { return p.Envelope.docTitle(p.PageTitle, defaultLoginTitle) }

// LangAttr returns the html lang attribute value.
func (p LoginPage) LangAttr() string { return p.Envelope.langAttr() }

// InfoPage renders GET /user/info. The page is login-gated: the integrator's
// page guard 302-redirects guests to /user/login before this render runs, so
// User is a required value here, not a pointer. It has no Canonical field —
// see the package doc.
type InfoPage struct {
	Envelope
	// PageTitle is the in-page heading; empty defaults to "资料设置".
	PageTitle string `json:"page_title,omitempty"`
	// User is the signed-in member; zero-value only for the empty-state render.
	User User `json:"user"`
}

// DocTitle builds the document <title> for the /user/info shell.
func (p InfoPage) DocTitle() string { return p.Envelope.docTitle(p.PageTitle, defaultInfoTitle) }

// LangAttr returns the html lang attribute value.
func (p InfoPage) LangAttr() string { return p.Envelope.langAttr() }

// RenderIndex executes the /user/index template into w.
func RenderIndex(w io.Writer, p IndexPage) error {
	return templates.ExecuteTemplate(w, "index.html", p)
}

// RenderLogin executes the /user/login template into w.
func RenderLogin(w io.Writer, p LoginPage) error {
	return templates.ExecuteTemplate(w, "login.html", p)
}

// RenderInfo executes the /user/info template into w.
func RenderInfo(w io.Writer, p InfoPage) error {
	return templates.ExecuteTemplate(w, "info.html", p)
}
