// Package user renders the default theme 会员中心（member center）page shell —
// the JavaScript-free first screens of GET /user/index, GET /user/login and the
// login-gated GET /user/info — as independent Go html/template pages that reuse
// the existing page.Item list model.
//
// This package is a self-contained feature slice: it owns the typed page models,
// the embedded html/template set and the three render entrypoints. It is not
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render these three pages
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/_user_layout.twig + index.twig +
// login.twig + info.twig, driven by app/web/controller/UserInfo.php and
// UserAuthPage.php): the first screen — document shell, title, the left member
// navigation, the /user/index visitor (会员专享权益) vs member (账户概览)
// branch, the /user/login form and the /user/info profile sheet — is fully
// server-rendered. The v11 left-nav toggle, profile/edit scripts, captcha
// refresh, OAuth authorize handshake and login submit are progressive
// enhancement driven by JavaScript and are intentionally absent here so the
// first screen stays readable and navigable without JS.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so no model here
//     has a Canonical field and no template renders one — a canonical URL is
//     structurally impossible, matching acceptance G08 (GET /user/index 游客
//     分支渲染，响应不含 page.canonical).
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the pages are
//     per-user and structurally uncacheable. This package likewise performs no
//     cache read/write; render.Render itself is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/info 等受保护页 302 到 /user/login
//     （v11 MemberPageGuard::LOGIN_PATH），以及 /user/login 已登录跳会员中心
//     首页 —— 不在本切片（页壳渲染），由整合人在 SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/default/user/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让
//     内部页面 API 直接调用本包的 RenderIndex/RenderLogin/RenderInfo。
//  3. 登录/注册提交、验证码、OAuth 授权握手、左栏折叠与资料编辑是 JS 渐进
//     增强，需要整合人接上前台内部 API 与主题脚本。
package user

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed index.html login.html info.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "index.html", "login.html", "info.html"))

// Member is the logged-in member summary rendered by the /user/index account
// overview and the /user/info profile sheet. Its shape mirrors the v11 UserInfo
// envelope (app/web/controller/UserInfo.php render()): id/name/nick_name/qq/
// email/phone/question plus UserProfileService::summary() points/group fields.
// Every field reaches the browser via html/template contextual escaping.
type Member struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	NickName string `json:"nick_name"`
	QQ       string `json:"qq,omitempty"`
	Email    string `json:"email,omitempty"`
	Phone    string `json:"phone,omitempty"`
	Question string `json:"question,omitempty"`

	// Points is the 金币 balance (v11 user.points, D18 台账, rendered raw).
	Points int `json:"points"`
	// GroupID is the primary member group (v11 user_group_map sort=0); free
	// groups are 1/2, paid groups are >=3.
	GroupID int `json:"group_id"`
	// GroupName is the resolved group display name.
	GroupName string `json:"group_name"`
	// EndTime is the paid-group expiry shown when GroupID >= 3 (v11
	// user.end_time for VIP members).
	EndTime string `json:"end_time,omitempty"`
}

// GroupIsFree reports whether the member is in a free group (group_id < 3),
// which the account overview uses to render 永久有效 instead of the paid
// expiry date — faithful to v11 index.twig/info.twig `user.group_id < 3`.
func (m Member) GroupIsFree() bool { return m.GroupID < 3 }

// IsVIP reports whether the member is in a paid group (group_id >= 3), which
// the account overview uses to render the VIP icon next to the group name.
func (m Member) IsVIP() bool { return m.GroupID >= 3 }

// GuestSection is the /user/index visitor branch (v11 index.twig `{% else %}`
// 会员专享权益 block), rendered only when IndexPage.Member is nil.
type GuestSection struct {
	// Title is the section heading; empty defaults to 会员专享权益.
	Title string `json:"title,omitempty"`
	// Benefits are the benefit bullets; empty renders the no-benefit
	// placeholder so the guest branch has a real server-rendered empty state.
	Benefits []string `json:"benefits,omitempty"`
	// Plans are the pricing-plan teaser cards (日卡/月卡/年卡); empty omits
	// the pricing deck.
	Plans []GuestPlan `json:"plans,omitempty"`
	// CTA is the call-to-action label; empty defaults to 查看套餐并开通会员.
	CTA string `json:"cta,omitempty"`
}

// GuestPlan is one pricing-plan teaser card on the /user/index visitor branch.
type GuestPlan struct {
	Name string `json:"name"`
	Tag  string `json:"tag,omitempty"`
	Hot  bool   `json:"hot,omitempty"`
}

// IndexPage renders GET /user/index. The page is reachable by guests: when
// Member is nil the template renders the visitor branch (GuestSection),
// otherwise the account overview cards. It has no Canonical field — see the
// package doc.
type IndexPage struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 会员中心 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`
	// Member is the logged-in member; nil renders the guest branch.
	Member *Member `json:"member,omitempty"`
	// Guest is the visitor-branch content, shown when Member is nil.
	Guest GuestSection `json:"guest,omitempty"`
}

// LoginPage renders GET /user/login. It is a JS-free first screen: the login
// form fields render server-side with a real POST action, the optional
// third-party login block is omitted when no provider is configured, and the
// page is never cached. It has no Canonical field — see the package doc.
type LoginPage struct {
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 用户登录 - site.name).
	Title string `json:"title,omitempty"`
	// Robots defaults to noindex,nofollow (v11 login.twig emits it explicitly).
	Robots string `json:"robots,omitempty"`
	Lang   string `json:"lang,omitempty"`

	// InviteCode prefills the optional invite-code input (v11 ?invite_code/?uid).
	InviteCode string `json:"invite_code,omitempty"`
	// OAuthError is the third-party callback failure message (issue #576);
	// empty omits the error tip.
	OAuthError string `json:"oauth_error,omitempty"`
	// OAuthProviders are the configured third-party providers (weixin/qq);
	// empty omits the whole 第三方登录 block (v11 oauth_providers).
	OAuthProviders []string `json:"oauth_providers,omitempty"`
}

// InfoPage renders GET /user/info. The page is login-gated: the integrator's
// page guard 302-redirects guests to /user/login before this render runs, so
// Member is a required value here, not a pointer. It has no Canonical field —
// see the package doc.
type InfoPage struct {
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的资料 - site.name).
	Title  string `json:"title,omitempty"`
	Robots string `json:"robots,omitempty"`
	Lang   string `json:"lang,omitempty"`

	Nav    []page.Item `json:"nav,omitempty"`
	Member Member      `json:"member"`
}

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
