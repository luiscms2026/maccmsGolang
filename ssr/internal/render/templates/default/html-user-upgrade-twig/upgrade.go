// Package userupgrade renders the default theme's 升级会员 (upgrade member)
// page (GET /user/upgrade, v11 UserGroupPage::upgrade(),
// theme/default/html/user/upgrade.twig + _upgrade_panel.twig, extended from
// _user_layout.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/upgrade.twig extending
// _user_layout.twig, driven by UserGroupPage::upgrade()): the first screen —
// the document shell, the title (升级会员组 - site.name), the left member
// navigation, the 在线充值/升级VIP tab bar, the recharge panel (quick-amount
// cards 50/100/200/500, the custom amount input, the tips line and the 确认充值
// button) and the 升级VIP panel (the dark overview hero with 到期时间/会员等级
// metrics, the hint line and the per-group plan deck: 包天/包周/包月/包年 with
// 金币 pricing and 免费开通 for zero-points tiers) — is fully server-rendered
// and readable without JavaScript. The page is guest-accessible (issue #1300,
// v10 guestAllowedGetActions contains upgrade); data-is-login carries the
// login state as 1/0 exactly like v11's `user is defined and user.id is
// defined`.
//
// The theme's interactive behaviour (the recharge/upgrade tab switch, the
// amount-card selection, the plan selection, the coupon panels, the seckill
// bar, the recharge modal handshake and the actual POST to
// /api/trade/groups/upgrade) is progressive enhancement driven by JavaScript
// (user-buy-upgrade-tabs.js / trade-upgrade-api.js / user-seckill.js /
// recharge-modal.js / user-coupon.js) and is intentionally absent here, so the
// first screen stays inert-but-readable without JS. The v11 `javascript:;`
// no-op plan links are neutralized to "#" and their JS hooks
// (data-id/data-name/data-points/data-long) are preserved as inert attributes.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href
// attributes. The only dynamic fields are the group name (text- and
// attribute-escaped), the group id (numeric), the tier points (numeric) and the
// pre-resolved document title / nav / site name. The SSR module and the server
// module are separate Go modules; the internal page API adapter maps the v11
// upgradeGroups() output (id/name/group_id/group_name/points_day/points_week/
// points_month/points_year) into Group.
package userupgrade

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed upgrade.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "upgrade.html"))

// Page is the typed model for the default theme 升级会员 page first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// The page is a member-center page and therefore never emits a canonical link
// (v11 MemberPageController.baseEnvelope() omits page.canonical) and never
// enters the page cache; there is consequently no Canonical field on this
// model, matching acceptance G08.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 升级会员组 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (upgrade has none by default; empty
	// omits the meta tag).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// IsLogin reports the login state rendered into data-is-login (v11
	// `user is defined and user.id is defined` → 1, else 0). The page is
	// guest-accessible, so this is informational for the JS that drives the
	// checkout, not a page guard.
	IsLogin bool `json:"is_login,omitempty"`

	// Groups are the purchasable paid member groups (v11 upgradeGroups(),
	// id>2 excluding guests/default members). Empty renders the 暂无可购买的
	// 会员套餐 empty state.
	Groups []Group `json:"groups,omitempty"`
}

// Group is one purchasable member group (v11 upgradeGroups() item). It
// re-declares the render-half of GroupUpgradeService::listPurchasableGroupPricing
// the first screen needs: the group identity (id/name plus the group_id/
// group_name aliases) and the per-tier points pricing (day/week/month/year).
type Group struct {
	// ID is the group id (v11 group.id, the `group_id` alias fallback).
	ID int64 `json:"id,omitempty"`
	// GroupID is the group id (v11 group.group_id, the canonical field). When
	// zero, GID falls back to ID.
	GroupID int64 `json:"group_id,omitempty"`
	// Name is the group display name (v11 group.name, fallback for GroupName).
	Name string `json:"name,omitempty"`
	// GroupName is the group display name (v11 group.group_name, the canonical
	// field). When empty, GName falls back to Name.
	GroupName string `json:"group_name,omitempty"`

	// PointsDay/Week/Month/Year are the per-tier 金币 prices (v11
	// points_day/points_week/points_month/points_year). A zero value renders
	// the 免费开通 tier exactly like v11 `pday == 0`.
	PointsDay   int `json:"points_day,omitempty"`
	PointsWeek  int `json:"points_week,omitempty"`
	PointsMonth int `json:"points_month,omitempty"`
	PointsYear  int `json:"points_year,omitempty"`
}

// GID resolves the group id (v11 `group.group_id|default(group.id)`).
func (g Group) GID() int64 {
	if g.GroupID != 0 {
		return g.GroupID
	}
	return g.ID
}

// GName resolves the group display name (v11
// `group.group_name|default(group.name)`).
func (g Group) GName() string {
	if g.GroupName != "" {
		return g.GroupName
	}
	return g.Name
}

// LangOr returns the <html lang>, defaulting to "zh-Hans" (v11 base layout
// `lang|default(site.default_lang)`, factory zh-Hans).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// HasGroups reports whether any group renders (v11 `groups|default([])` is
// non-empty). When false, the template renders the 暂无可购买的会员套餐 empty
// state instead of the group deck.
func (p Page) HasGroups() bool { return len(p.Groups) > 0 }

// Render executes the default theme 升级会员 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "upgrade.html", p)
}
