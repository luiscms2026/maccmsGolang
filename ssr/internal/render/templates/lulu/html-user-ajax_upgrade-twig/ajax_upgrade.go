// Package ajaxupgrade renders the lulu (噜噜视频) theme "upgrade membership"
// permission-gate HTMX fragment (v11 `GET /user/ajax_upgrade` → UserGroupPage::
// ajaxUpgrade → theme/lulu/html/user/ajax_upgrade.twig + its partial
// lulu/html/user/_upgrade_plans.twig + widget/i18n.twig + widget/icon.twig) as
// a server-side, JavaScript-free fragment.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this fragment through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the template is a pure fragment (no <!DOCTYPE html>, no
// <html>/<head>/<body>), because UserGroupPage::ajaxUpgrade() returns
// `json($html)` — the rendered HTML string is the response body, wrapped in a
// JSON string by the controller (app/web/controller/UserGroupPage.php:135).
// It renders the permission-gate "upgrade membership" panel used inside the
// locked-content dialogs (issue #821): the embed header (升级会员 + the fixed
// copy 选择时长后使用金币开通), the per-group plan grid (the four duration
// cards 日卡/周卡/月卡/年卡 with the group's points_day/week/month/year prices,
// the month card featured as the default for the FIRST group only, the year
// card carrying the 超值 badge), and — only when at least one group exists —
// the submit button + the hidden validation message element. When there are no
// purchasable groups it renders the v11 neutral empty state (暂无可购买的会员
// 套餐 / 请联系管理员在后台启用付费会员组并设置价格) and no submit button.
//
// v11 data contract (UserGroupPage::ajaxUpgrade / upgradeGroups):
//
//   - `groups` is the `GroupUpgradeService::listPurchasableGroupPricing()`
//     result mapped to {id, name, group_id, group_name, points_day,
//     points_week, points_month, points_year, price, prices}. The fragment only
//     reads group_id|id and group_name|name plus the four points_* values
//     (_upgrade_plans.twig); price/prices are carried for wire parity with the
//     full /user/upgrade page but not rendered here.
//   - `user` is only set when a member is signed in and only contains
//     {id, name} (UserGroupPage.php:131) — `user.points` is NOT passed by the
//     controller, so data-points renders 0 in v11 even for signed-in members.
//     The renderer still honours User.Points when the page API enriches it, to
//     match `user.points|default(0)`.
//
// Escaping contract (v11 ajax_upgrade.twig / _upgrade_plans.twig):
//
//   - `gname|e('html_attr')` is applied to the group name before it goes into
//     `data-name`; in this renderer every field is escaped contextually by
//     html/template (text/attribute), so the same group name is escaped in
//     <h2>, the grid aria-label and the card data-name without double-escaping.
//   - The plan tags/spans, the 推荐/超值/免费 chips and the empty-state copy are
//     literal strings in the twig (not i18n lookups), reproduced verbatim.
//   - Only two strings go through the theme i18n widget — unlock_upgrade and
//     member_points — and, like every sibling lulu slice, this renderer emits
//     their zh-Hans values (升级会员 / 金币) as injectable defaults; the other
//     8 languages are resolved by the theme/i18n layer or pre-resolved by the
//     page API, not by this slice.
//
// Progressive enhancement deliberately absent (so the fragment stays readable
// and functional without JavaScript):
//
//   - `mine-upgrade.js` reads data-mine-upgrade / data-logged / data-points and
//     wires the plan cards (data-upgrade-plan) and the submit button
//     (data-mine-upgrade-submit) to POST /api/trade/groups/upgrade; the
//     validation message element (data-mine-upgrade-msg) is populated by that
//     script. The renderer only emits the static markup + data attributes the
//     script expects; it performs no network call and no points deduction.
//
// Caching: the page is per-identity (会员态/私有 per page-matrix.tsv) and must
// never enter the page cache; the internal page API must serve it with
// no-store headers. This renderer is stateless.
//
// v11 route: GET /user/ajax_upgrade (and the legacy /index.php/user/ajax_upgrade
// which routes.tsv marks 排除旧入口) → UserGroupPage::ajaxUpgrade
// (app/web/route/route.php:282-283).
package ajaxupgrade

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed ajax_upgrade.html
var ajaxUpgradeFS embed.FS

// ajaxUpgradeTmpl parses the embedded template; ParseFS names it by its base
// name ("ajax_upgrade.html"), the name the shared renderer must dispatch to once
// the embed glob includes templates/lulu/html-user-ajax_upgrade-twig/*. The
// FuncMap provides the lulu inline-SVG icon renderer (widget/icon.twig), which
// this fragment needs for the crown badge and the plan check mark.
var ajaxUpgradeTmpl = template.Must(template.New("ajax_upgrade.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(ajaxUpgradeFS, "ajax_upgrade.html"))

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	// defaultUnlockUpgrade is v11 i18n unlock_upgrade (zh-Hans) "升级会员".
	defaultUnlockUpgrade = "升级会员"
	// defaultMemberPoints is v11 i18n member_points (zh-Hans) "金币".
	defaultMemberPoints = "金币"
)

// iconBodies maps the two icon.twig names this fragment uses to their inner SVG
// path markup. These are static, trusted strings (never user input); svgIcon
// embeds them into the fixed inline-SVG shell of widget/icon.twig.
var iconBodies = map[string]string{
	"crownSolid": `<path fill="currentColor" stroke="none" d="M12 2.25 8.8 7.1 3.25 5 4.9 16.5h14.2l1.65-11.5-5.55 2.1L12 2.25z"/><path fill="currentColor" stroke="none" d="M5.75 18.25h12.5v2.75H5.75v-2.75z"/>`,
	"check":      `<path d="m5 12.5 4.5 4.5L19 7"/>`,
}

// svgIcon renders the lulu widget/icon.twig inline-SVG for the named icon at the
// given size and stroke width. An empty stroke falls back to the icon.twig
// default "1.8"; the crownSolid badge is rendered with stroke "0" exactly as the
// twig `{name: 'crownSolid', size: 14, stroke: 0}`. Unknown names render an
// empty, aria-hidden SVG body, mirroring the v11 icon.twig fallback.
func svgIcon(name string, size int, stroke string) template.HTML {
	if size <= 0 {
		size = 20
	}
	if stroke == "" {
		stroke = "1.8"
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, stroke, body))
}

// User is the optional signed-in member summary (v11 user = {id, name}). Every
// field that reaches the browser is escaped contextually by html/template.
type User struct {
	// ID is the member id (v11 user.id); data-logged is "1" only when ID > 0.
	ID int `json:"id"`
	// Name is the member name (v11 user.name), carried for wire parity; it is
	// not rendered by this fragment.
	Name string `json:"name,omitempty"`
	// Points is the 金币 balance (v11 user.points). The v11 controller does not
	// pass points to ajax_upgrade, so it defaults to 0 there; the page API may
	// enrich it and it is then rendered into data-points.
	Points int64 `json:"points,omitempty"`
}

// Group is one purchasable paid member group (v11 upgradeGroups() item). The
// fragment reads group_id/group_name with an id/name fallback and the four
// points_* values; price/prices are carried for wire parity with /user/upgrade
// but not rendered by this fragment.
type Group struct {
	// ID is v11 group.id (the fallback used when group_id is absent).
	ID int `json:"id,omitempty"`
	// Name is v11 group.name (the fallback used when group_name is absent).
	Name string `json:"name,omitempty"`
	// GroupID is v11 group.group_id (preferred over id, like _upgrade_plans.twig
	// `group.group_id|default(group.id)`).
	GroupID int `json:"group_id,omitempty"`
	// GroupName is v11 group.group_name (preferred over name).
	GroupName string `json:"group_name,omitempty"`

	// PointsDay/PointsWeek/PointsMonth/PointsYear are the per-duration 金币
	// prices (v11 points_day/points_week/points_month/points_year); 0 means the
	// plan is free and renders 免费.
	PointsDay   int64 `json:"points_day,omitempty"`
	PointsWeek  int64 `json:"points_week,omitempty"`
	PointsMonth int64 `json:"points_month,omitempty"`
	PointsYear  int64 `json:"points_year,omitempty"`

	// Price is the localized price summary (v11 group.price), carried for wire
	// parity with /user/upgrade but not rendered here.
	Price string `json:"price,omitempty"`
}

// Page is the typed model for the lulu theme ajax_upgrade fragment.
type Page struct {
	// UnlockUpgrade is the header + submit button label (v11 i18n
	// unlock_upgrade); empty defaults to "升级会员" (zh-Hans).
	UnlockUpgrade string `json:"unlock_upgrade,omitempty"`
	// MemberPoints is the plan price unit label (v11 i18n member_points); empty
	// defaults to "金币" (zh-Hans).
	MemberPoints string `json:"member_points,omitempty"`

	// User is the optional signed-in member; nil renders data-logged="0".
	User *User `json:"user,omitempty"`
	// Groups is the purchasable paid member group list; empty renders the
	// neutral empty state and no submit button.
	Groups []Group `json:"groups,omitempty"`
}

// Plan is one of the four static duration cards (day/week/month/year) rendered
// per group. It is derived from the group's points_* values, never part of the
// wire model.
type Plan struct {
	// Long is the data-long discriminator (day/week/month/year).
	Long string
	// Tag is the card label (日卡/周卡/月卡/年卡).
	Tag string
	// Span is the duration caption (24 小时/7 天/30 天/365 天).
	Span string
	// Points is the 金币 price; 0 renders 免费.
	Points int64
	// Featured marks the month card as the default plan for the FIRST group only
	// (v11 `featured: loop.first`).
	Featured bool
	// Badge is the alternate chip text (超值 for the year card).
	Badge string
}

// Logged returns the data-logged attribute value: "1" when a member with a
// positive id is signed in, else "0" (v11 `user.id|default(0) > 0 ? '1' : '0'`).
func (p Page) Logged() string {
	if p.User != nil && p.User.ID > 0 {
		return "1"
	}
	return "0"
}

// Points returns the data-points attribute value (v11 `user.points|default(0)`),
// 0 for guests and members without a points enrichment.
func (p Page) Points() int64 {
	if p.User == nil {
		return 0
	}
	return p.User.Points
}

// HasGroups reports whether the plan grid + submit button render (v11
// `groups|default([])|length`).
func (p Page) HasGroups() bool { return len(p.Groups) > 0 }

// UnlockUpgradeText returns the header/submit label, defaulting to "升级会员".
func (p Page) UnlockUpgradeText() string {
	if p.UnlockUpgrade != "" {
		return p.UnlockUpgrade
	}
	return defaultUnlockUpgrade
}

// MemberPointsText returns the plan price unit, defaulting to "金币".
func (p Page) MemberPointsText() string {
	if p.MemberPoints != "" {
		return p.MemberPoints
	}
	return defaultMemberPoints
}

// GID resolves the group id (v11 `group.group_id|default(group.id)`).
func (g Group) GID() int {
	if g.GroupID != 0 {
		return g.GroupID
	}
	return g.ID
}

// GName resolves the group display name (v11 `group.group_name|default(group.name)`).
func (g Group) GName() string {
	if g.GroupName != "" {
		return g.GroupName
	}
	return g.Name
}

// Plans builds the four static duration cards for this group, with the month
// card featured only when featuredMonth is true (v11 `featured: loop.first`,
// i.e. only the first group's month card is the default).
func (g Group) Plans(featuredMonth bool) []Plan {
	return []Plan{
		{Long: "day", Tag: "日卡", Span: "24 小时", Points: g.PointsDay},
		{Long: "week", Tag: "周卡", Span: "7 天", Points: g.PointsWeek},
		{Long: "month", Tag: "月卡", Span: "30 天", Points: g.PointsMonth, Featured: featuredMonth},
		{Long: "year", Tag: "年卡", Span: "365 天", Points: g.PointsYear, Badge: "超值"},
	}
}

// Render executes the lulu theme ajax_upgrade fragment into w. Defaults are
// applied to a local copy (the two i18n labels) so the embedded template can
// read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.UnlockUpgrade == "" {
		p.UnlockUpgrade = defaultUnlockUpgrade
	}
	if p.MemberPoints == "" {
		p.MemberPoints = defaultMemberPoints
	}
	return ajaxUpgradeTmpl.Execute(w, p)
}
