// Package userajaxinfo renders the default theme 基本资料 (basic profile)
// fragment — the JavaScript-free server-side HTML of `index.php/user/ajax_info`
// (issue #821, v10 `User.php:42-45`) — as an independent Go html/template
// partial. The fragment does NOT wrap the member-center page layout: v11
// `theme/default/html/user/ajax_info.twig` is a bare `<link>` + `.user-info-sheet`
// snippet injected into the user center, and its data source is identical to
// `GET /user/info` (app/web/controller/UserInfo.php::ajaxInfo → render()).
//
// This package is a self-contained feature slice: it owns the typed fragment
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this fragment
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/ajax_info.twig): the read-only
// 基本资料 sheet — the stylesheet link (`asset('css/user-info.css')` →
// `/theme/default/asset/css/user-info.css` for the built-in pack), the
// `.user-info-sheet.user-ajax-info` container with the `data-user-ajax-info`
// hook, the `user_base_info` heading, and the twelve static rows (用户名 /
// 昵称 / 所属会员组 / 账户金币 / 会员期限 / QQ号码 / Email地址 / 注册时间 /
// 上次登录 / 登录次数 / 登录IP / 登录时间), the conditional 访问链接 row
// (only when visit_link is non-empty) and the 修改资料 nav link to `/user/info`
// — is fully server-rendered and readable without JavaScript.
//
// Field contract (v11 UserInfo::render): `user` is the merged envelope of the
// raw user columns (name/nick_name/qq/email), UserProfileService::summary()
// (points/group identity) and UserProfileService::loginInfo()
// (reg_time/last_login_at/login_count/login_ip/login_at). The twig reads
// `user.group_id`/`user.group_name`/`user.end_time`; the Go model re-declares
// these names directly (matching the sibling `default/user` package's Member
// wire shape), so the integrator maps summary().primary_group.id → GroupID,
// primary_group.name → GroupName and vip_end_at → EndTime — the same resolution
// already adopted by the full-page `default/user` slice. `visit_link` stays a
// top-level field exactly as v11 renders it (`user/visit?uid=` promotion link,
// present only when `invite.invite_visit_points > 0`).
//
// Escaping contract: every model field reaches the browser via html/template
// contextual escaping (text context for the row values, attribute context for
// the conditional `data-lang="string_type_no_data"` marker); the only URL this
// fragment emits is the fixed literal `/user/info` href and the fixed stylesheet
// path — no caller-supplied URL is ever placed in an href/src, so there is no
// `javascript:` scheme surface.
//
// Two structural guarantees, mirroring v11 exactly:
//
//  1. The fragment never emits `<link rel="canonical">` and has no canonical
//     field — it is a partial injected into the member center, whose envelope
//     (MemberPageController::baseEnvelope) omits page.canonical for every
//     member page.
//  2. The fragment never enters the page cache. v11's MemberPageController and
//     its subclasses never call PageCacheGate (opt-in), so the member data is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/ajax_info 由 08-member 的登录守卫 302 到
//     /user/login（v11 MemberPageGuard::LOGIN_PATH），不在本切片（片段渲染）。
//  2. 数据源：片段数据与 /user/info 同源（UserInfo::render），由整合人把
//     内部用户读模型（summary + loginInfo）映射进 Member/VisitLink；本切片只
//     定义渲染契约。
//  3. render.Render 的 embed 通配不递归 templates/default/html-user-ajax_info-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package userajaxinfo

import (
	"embed"
	"html/template"
	"io"
)

// assetCSS is the default (built-in) theme stylesheet for the user center
// (v11 `{{ asset('css/user-info.css') }}`; ThemeExtension::assetUrl resolves the
// built-in pack to /theme/default/asset/{relative}).
const assetCSS = "/theme/default/asset/css/user-info.css"

//go:embed ajax_info.html
var fragmentFS embed.FS

// fragmentTmpl parses the embedded fragment; ParseFS names it by its base name
// ("ajax_info.html"), the name the shared renderer must dispatch to once the
// embed glob includes templates/default/html-user-ajax_info-twig/*.
var fragmentTmpl = template.Must(template.ParseFS(fragmentFS, "ajax_info.html"))

// Member is the logged-in member summary rendered by the 基本资料 fragment.
// Its shape mirrors the v11 UserInfo::render envelope fields the twig reads:
// name/nick_name/qq/email (raw user columns) plus points/group identity
// (summary) and reg_time/last_login_at/login_count/login_ip/login_at
// (loginInfo). Every field reaches the browser via html/template contextual
// escaping.
type Member struct {
	// Name is the login account (v11 user.name), rendered verbatim; empty
	// renders an empty value (no 暂无 placeholder — v11 `name|default("")`).
	Name string `json:"name,omitempty"`
	// NickName is the display nickname (v11 user.nick_name); empty renders the
	// 暂无 placeholder with data-lang="string_type_no_data" (v11 elvis `?:`).
	NickName string `json:"nick_name,omitempty"`
	// GroupID is the primary member group (v11 user_group_map sort=0); free
	// groups are 1/2, paid groups are >=3.
	GroupID int `json:"group_id"`
	// GroupName is the resolved group display name.
	GroupName string `json:"group_name,omitempty"`
	// Points is the 金币 balance (v11 user.points, D18 台账, rendered raw).
	Points int `json:"points"`
	// EndTime is the paid-group expiry shown when GroupID >= 3 (v11
	// user.vip_end_at for VIP members).
	EndTime string `json:"end_time,omitempty"`
	// QQ is the bound QQ number (v11 user.qq); empty renders the 暂无
	// placeholder.
	QQ string `json:"qq,omitempty"`
	// Email is the bound email (v11 user.email); empty renders the 暂无
	// placeholder.
	Email string `json:"email,omitempty"`
	// RegTime is the registration time (v11 user.created_at via loginInfo).
	RegTime string `json:"reg_time,omitempty"`
	// LastLoginAt is the last login time (v11 user.last_login_at).
	LastLoginAt string `json:"last_login_at,omitempty"`
	// LoginCount is the login count (v11 user.login_count, rendered raw).
	LoginCount int `json:"login_count"`
	// LoginIP is the last login IP (v11 user.login_ip).
	LoginIP string `json:"login_ip,omitempty"`
	// LoginAt is the current login time (v11 user.login_at).
	LoginAt string `json:"login_at,omitempty"`
}

// IsVIP reports whether the member is in a paid group (group_id >= 3), which
// the fragment uses to render the VIP icon next to the group name (v11
// `user.group_id >= 3`).
func (m Member) IsVIP() bool { return m.GroupID >= 3 }

// GroupIsFree reports whether the member is in a free group (group_id < 3),
// which the fragment uses to render 永久有效 instead of the paid expiry date
// (v11 `user.group_id < 3`).
func (m Member) GroupIsFree() bool { return m.GroupID < 3 }

// NickNameOr returns the nickname, or the 暂无 placeholder when empty (v11
// `user.nick_name ?: '暂无'`).
func (m Member) NickNameOr() string {
	if m.NickName == "" {
		return "暂无"
	}
	return m.NickName
}

// QQOr returns the QQ number, or the 暂无 placeholder when empty (v11
// `user.qq ?: '暂无'`).
func (m Member) QQOr() string {
	if m.QQ == "" {
		return "暂无"
	}
	return m.QQ
}

// EmailOr returns the email, or the 暂无 placeholder when empty (v11
// `user.email ?: '暂无'`).
func (m Member) EmailOr() string {
	if m.Email == "" {
		return "暂无"
	}
	return m.Email
}

// Page is the typed model for the default theme 基本资料 fragment. It has no
// canonical, title, robots or lang fields — the fragment is injected into the
// member-center envelope, which owns those (see the package doc). Every field
// reaches the browser via html/template contextual escaping.
type Page struct {
	// Member is the logged-in member summary (required: the page guard
	// 302-redirects guests before this render runs).
	Member Member `json:"member"`
	// VisitLink is the access-promotion link (v11 visit_link, the
	// `/user/visit?uid=` URL built only when invite.invite_visit_points > 0);
	// empty omits the 访问链接 row entirely (v11 `{% if visit_link is not empty %}`).
	VisitLink string `json:"visit_link,omitempty"`
}

// Render executes the default theme 基本资料 fragment into w.
func Render(w io.Writer, p Page) error {
	return fragmentTmpl.Execute(w, p)
}
