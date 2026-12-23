// Package ajaxupgrade renders the default theme 升级会员 fragment
// (`/user/ajax_upgrade`, v11 UserGroupPage::ajaxUpgrade,
// theme/default/html/user/ajax_upgrade.twig + _upgrade_panel.twig) as an
// independent Go html/template fragment.
//
// This package is a self-contained feature slice: it owns the typed fragment
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this fragment
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the controller returns the rendered fragment as a JSON
// string (`json((string) ThemeRenderer::render(..., 'user/ajax_upgrade',
// ..., true))`), so this package renders the inner HTML only — two stylesheet
// links, the `.ajax-upgrade-pop` wrapper whose `data-is-login` reflects the
// optional `user` envelope, the shared upgrade panel (the same
// `_upgrade_panel.twig` body that `/user/upgrade` embeds) and the
// `trade-upgrade-api.js` script tag. The panel renders the purchasable paid
// member groups (id > 2) with the day/week/month/year plan cards, the
// hero/metrics header, the seckill + coupon JS mount points and the 确认 submit
// control. The per-card prices, the metric values and the 确认 submit are
// driven by JavaScript (trade-upgrade-api.js reads the data-* attributes and
// fills the `--` placeholders), so the server-rendered fragment keeps them as
// the v11 defaults.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template. The plan links are inert (`href="#"`) instead
// of v11's `href="javascript:;"` — the JavaScript-free first-screen convention
// of this module never emits a javascript: URL; trade-upgrade-api.js selects on
// `.grade` and reads data-id/data-name/data-points/data-long, so the href value
// does not affect behaviour. The model re-declares the fragment half of the v11
// view (GroupUpgradeService::listPurchasableGroupPricing reduced to the fields
// the panel renders) instead of importing it because the SSR module and the
// server module are separate Go modules; the integrator maps each
// group_id/group_name/points_* into Group and the optional logged-in member
// into User.
package ajaxupgrade

import (
	"embed"
	"html/template"
	"io"
)

// Static asset URLs mirroring v11: asset('css/…') resolves to the built-in
// default pack path `/theme/default/asset/css/…` (ThemeExtension::assetUrl),
// while the script and images are hardcoded in the v11 template as
// `/theme/default/js/…` and `/theme/default/images/…`.
const (
	cssUserBuy     = "/theme/default/asset/css/user-buy.css"
	cssUserUpgrade = "/theme/default/asset/css/user-upgrade.css"
	jsTradeUpgrade = "/theme/default/js/trade-upgrade-api.js"
)

//go:embed upgrade.html
var upgradeFS embed.FS

var upgradeTmpl = template.Must(template.ParseFS(upgradeFS, "upgrade.html"))

// User is the optional logged-in member envelope (v11 $data['user'] =
// ['id' => …, 'name' => …], set only when a member is resolved). The fragment
// renders only the presence of User into data-is-login; Name is carried for
// the wire contract.
type User struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
}

// Group is one purchasable paid member group (v11 upgradeGroups(), reduced to
// the fields the panel renders). group_id/group_name are the canonical keys;
// id/name are the v11 fallback keys the template resolves via
// `group_id|default(group.id)` / `group_name|default(group.name)`.
type Group struct {
	// ID is the group id (v11 group.id), used only when GroupID is zero.
	ID int64 `json:"id,omitempty"`
	// Name is the group name (v11 group.name), used only when GroupName is empty.
	Name string `json:"name,omitempty"`
	// GroupID is the canonical group id (v11 group.group_id).
	GroupID int64 `json:"group_id,omitempty"`
	// GroupName is the canonical group display name (v11 group.group_name).
	GroupName string `json:"group_name,omitempty"`
	// PointsDay/Week/Month/Year are the per-duration prices in points
	// (v11 points_day/points_week/points_month/points_year). 0 renders the
	// 免费开通 card (v11 `pday == 0`).
	PointsDay   int64 `json:"points_day,omitempty"`
	PointsWeek  int64 `json:"points_week,omitempty"`
	PointsMonth int64 `json:"points_month,omitempty"`
	PointsYear  int64 `json:"points_year,omitempty"`
	// Price is the pre-formatted per-month price copy (v11 price). Carried for
	// the wire contract; the fragment does not render it.
	Price string `json:"price,omitempty"`
}

// GID resolves the group id (v11 `group.group_id|default(group.id)`): the
// canonical GroupID wins, otherwise the fallback ID.
func (g Group) GID() int64 {
	if g.GroupID != 0 {
		return g.GroupID
	}
	return g.ID
}

// GName resolves the group name (v11 `group.group_name|default(group.name)`):
// the canonical GroupName wins, otherwise the fallback Name.
func (g Group) GName() string {
	if g.GroupName != "" {
		return g.GroupName
	}
	return g.Name
}

// Fragment is the typed model for the default theme 升级会员 ajax fragment.
// Every field that reaches the browser is escaped contextually by html/template.
type Fragment struct {
	// Groups is the purchasable paid member group list (v11 groups). Empty
	// renders the server-side 暂无可购买的会员套餐 placeholder.
	Groups []Group `json:"groups,omitempty"`
	// User is the optional logged-in member (v11 user). Presence drives the
	// data-is-login attribute.
	User *User `json:"user,omitempty"`
}

// IsLogin mirrors v11 `user is defined and user.id is defined`: the wrapper
// emits data-is-login="1" only when a member envelope is present.
func (f Fragment) IsLogin() bool { return f.User != nil }

// Render executes the default theme 升级会员 ajax fragment into w.
func Render(w io.Writer, f Fragment) error {
	return upgradeTmpl.Execute(w, f)
}
