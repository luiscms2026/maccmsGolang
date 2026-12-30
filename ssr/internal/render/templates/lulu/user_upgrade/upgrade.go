// Package user_upgrade renders the lulu (噜噜视频) theme member-center upgrade
// page (`GET /user/upgrade`, v11 `UserGroupPage::upgrade()`,
// theme/lulu/html/user/upgrade.twig + _upgrade_plans.twig) as a server-side,
// JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into templates/lulu/*),
// so the internal page API must render this page through this package directly
// — that wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/upgrade.twig, which extends
// lulu/html/layout/base.twig and hides the topnav/tabbar/site-ads/footer, and
// lulu/html/user/_upgrade_plans.twig): the first screen — the mine-shell
// compact bar (back to /user/index + 升级会员 title), the 当前会员状态 VIP
// pass (membership tier, expiry, points balance, recharge entry, perks), the
// 选择会员套餐 sheet (h1 + description), the per-group day/week/month/year
// plan cards and the checkout summary + hint — is fully server-rendered and
// readable without JavaScript. The theme-toggle button (data-k-theme-toggle),
// the `<script src="mine-upgrade.js">` loader, the popup ad slot and the
// actual plan selection/checkout are progressive enhancement driven by
// JavaScript and are intentionally absent here, so the first screen stays
// readable and navigable without JS. The data-mine-* / data-upgrade-plan
// attributes carrying server-resolved state (logged/points/vip-active/group
// id/name/pricing) are preserved verbatim for the eventual JS wiring.
//
// Guest access: v11 issue #1300 makes GET /user/upgrade guest-accessible (先看
// 套餐，开通时由前台脚本引导登录), so User may be nil — the guest branch
// renders the same VIP pass defaults (普通会员 / 未开通 / 0 金币) and the
// 登录后可使用金币开通 · 去登录 hint. Member pages never emit
// <link rel="canonical"> (08-member.md E + G08, MemberPageController
// baseEnvelope omits page.canonical) and never enter the page cache; this
// package has no Canonical field and performs no cache read/write.
//
// Pricing: the purchasable paid groups (id>2) and their day/week/month/year
// points pricing come from v11 GroupUpgradeService::listPurchasableGroupPricing()
// via UserGroupPage::upgradeGroups() (points_day/points_week/points_month/
// points_year); the actual upgrade still goes through POST /api/trade/groups/upgrade
// (trade domain, out of scope here). A zero-priced plan renders 免费; the
// month plan is the default/featured (推荐) card only for the first group
// (v11 loop.first), and the year plan always carries the 超值 badge.
package user_upgrade

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed upgrade.html
var upgradeFS embed.FS

// upgradeTmpl parses the embedded template; ParseFS names it by its base name
// ("upgrade.html"), the name the shared renderer must dispatch to once the
// embed glob includes templates/lulu/html-user-upgrade-twig/*.
var upgradeTmpl = template.Must(template.ParseFS(upgradeFS, "upgrade.html"))

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang       = "zh-Hans"
	defaultPageTitle  = "升级会员" // v11 i18n unlock_upgrade
	defaultGroupLabel = "普通会员" // v11 fallback when no primary group name
	pointsUnit        = "金币"   // v11 i18n member_points
	notOpenLabel      = "未开通"  // v11 i18n member_vip_not_open
	expireSuffix      = " 到期"  // v11 upgrade.twig expiry copy suffix
)

// Page is the typed model for the lulu theme member-center upgrade first
// screen. Every field that reaches the browser is escaped contextually by
// html/template. Member pages carry no Canonical/Robots/alternates fields:
// they are outside url_rule and must never emit page.canonical (08-member.md
// E + G08).
type Page struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle|升级会员} - {SiteName}" (v11 block title
	// `{{ _title }} - {{ _doc_site }}`).
	Title string `json:"title,omitempty"`
	// PageTitle is the compact-bar title fallback (v11 unlock_upgrade, zh-Hans
	// "升级会员"); empty defaults to "升级会员".
	PageTitle string `json:"page_title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// User is the resolved member summary. nil renders the guest branch (v11
	// issue #1300: guests may enter and browse the plans).
	User *User `json:"user,omitempty"`

	// Groups are the purchasable paid member groups (id>2) with their
	// day/week/month/year points pricing (v11 UserGroupPage::upgradeGroups()).
	Groups []Group `json:"groups,omitempty"`

	// PayEnabled toggles the recharge entries (去充值 / 前往钱包充值). A nil
	// pointer means "not configured" and defaults to enabled, matching v11
	// `pay_enabled|default(true)`.
	PayEnabled *bool `json:"pay_enabled,omitempty"`
}

// User is the resolved member summary consumed by the VIP pass (v11
// MemberTwigUser::fromModel() + UserProfileService::summary(): user_id /
// user_points / primary_group.name / vip_end_at). Every field reaches the
// browser via html/template contextual escaping.
type User struct {
	// ID is the member id (v11 user_id); >0 means signed in.
	ID int64 `json:"id,omitempty"`
	// Points is the 金币 balance (v11 user_points / user.points, D18 台账).
	Points int64 `json:"points,omitempty"`
	// GroupName is the primary group display name (v11 primary_group.name
	// fallback group_name); empty renders 普通会员.
	GroupName string `json:"group_name,omitempty"`
	// VipEndAt is the raw VIP expiry (v11 vip_end_at, "Y-m-d H:i:s" or empty);
	// the date part is shown with the 到期 suffix when VipActive.
	VipEndAt string `json:"vip_end_at,omitempty"`
	// VipActive is the pre-resolved "vip_end_at > now" verdict (v11
	// `_vip_end_ts > now`), resolved by the internal page API before render.
	VipActive bool `json:"vip_active,omitempty"`
}

// Group is one purchasable paid member group with its four-period pricing
// (v11 UserGroupPage::upgradeGroups(): group_id/group_name and
// points_day/week/month/year).
type Group struct {
	// ID is the group id (v11 group_id), used by the plan card data-id and the
	// eventual POST /api/trade/groups/upgrade payload.
	ID int64 `json:"id,omitempty"`
	// Name is the group display name (v11 group_name), the plan-group title.
	Name string `json:"name,omitempty"`
	// PointsDay/PointsWeek/PointsMonth/PointsYear are the per-period prices in
	// 金币 (v11 points_day/points_week/points_month/points_year).
	PointsDay   int64 `json:"points_day,omitempty"`
	PointsWeek  int64 `json:"points_week,omitempty"`
	PointsMonth int64 `json:"points_month,omitempty"`
	PointsYear  int64 `json:"points_year,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the compact-bar title, defaulting to "升级会员".
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 block title): Title when
// set, otherwise "{PageTitleOr} - {SiteName}", otherwise PageTitleOr alone.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// Logged reports whether a member is signed in (v11 `_logged`:
// user_id|id > 0). Guests and nil users resolve false.
func (p Page) Logged() bool { return p.User != nil && p.User.ID > 0 }

// Points returns the 金币 balance (v11 `_points`), 0 for guests/nil users.
func (p Page) Points() int64 {
	if p.User == nil {
		return 0
	}
	return p.User.Points
}

// GroupLabel returns the VIP-pass tier (v11 `_group_label`): the primary
// group name, falling back to 普通会员.
func (p Page) GroupLabel() string {
	if p.User != nil && p.User.GroupName != "" {
		return p.User.GroupName
	}
	return defaultGroupLabel
}

// VipActive reports whether the signed-in member has an active VIP (v11
// `_vip_active`); guests and inactive members resolve false.
func (p Page) VipActive() bool { return p.User != nil && p.User.VipActive }

// VipExpireText returns the expiry stat (v11 vip-pass__expiry): the VIP end
// date + 到期 suffix when active, otherwise 未开通.
func (p Page) VipExpireText() string {
	if p.VipActive() {
		return p.VipEndDate() + expireSuffix
	}
	return notOpenLabel
}

// VipEndDate returns the date part (Y-m-d) of the raw VipEndAt, matching v11
// `_vip_raw|date('Y-m-d')`. The page API may pre-format it; this derivation
// covers the raw "Y-m-d H:i:s" shape (first 10 runes) and any shorter date.
func (p Page) VipEndDate() string {
	if p.User == nil {
		return ""
	}
	return datePart(p.User.VipEndAt)
}

// PayShown reports whether the recharge entries (去充值 / 前往钱包充值) render.
// A nil PayEnabled means "not configured" and defaults to shown, matching v11
// `pay_enabled|default(true)`.
func (p Page) PayShown() bool { return p.PayEnabled == nil || *p.PayEnabled }

// HasGroups reports whether any purchasable group renders (v11
// `_groups|length` gate for the checkout footer).
func (p Page) HasGroups() bool { return len(p.Groups) > 0 }

// SubmitLabel returns the checkout submit copy (v11 upgrade-checkout__submit):
// 立即续费 for an active VIP, otherwise 立即开通.
func (p Page) SubmitLabel() string {
	if p.VipActive() {
		return "立即续费"
	}
	return "立即开通"
}

// PayOn returns a non-nil pointer to true (recharge entries shown).
func PayOn() *bool { b := true; return &b }

// PayOff returns a non-nil pointer to false (recharge entries hidden).
func PayOff() *bool { b := false; return &b }

// datePart extracts the leading "Y-m-d" date from a raw vip_end_at value
// ("2026-12-31 23:59:59" → "2026-12-31"); it is empty for an empty/whitespace
// value and returns the trimmed value unchanged when it has no "Y-m-d" prefix.
func datePart(v string) string {
	raw := strings.TrimSpace(v)
	if raw == "" {
		return ""
	}
	// v11 stores vip_end_at as "Y-m-d H:i:s"; the date is the first 10 runes.
	r := []rune(raw)
	if len(r) >= 10 && r[4] == '-' && r[7] == '-' {
		return string(r[:10])
	}
	return raw
}

// Render executes the lulu member-center upgrade template into w. Defaults are
// applied to a local copy (language and page title) so the embedded template
// can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return upgradeTmpl.Execute(w, p)
}
