// Package usercheckin renders the default theme 会员中心「每日签到」page —
// the JavaScript-free first screen of GET /user/checkin — as an independent Go
// html/template page that reuses the sign read model's info() shape (v11
// SignInService::info(), GET /api/sign/info) and the member summary (points +
// portrait).
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/checkin.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserCheckin.php): the
// first screen — document shell, the resolved title, the left member
// navigation, the mobile back-to-member-center header, the hero card (avatar +
// current balance), the streak line (连续天数 + next-milestone hint), the
// milestone grid (grouped in bands of three, each with claimed/claimable/
// locked status), the sign-in CTA (guest 登录后签到 vs member 今日签到/今日已
// 签到) and the rules list — is fully server-rendered. The v11 sign-in submit,
// milestone claim, avatar fallback and i18n data-lang/data-lang-vars enrichment
// are progressive enhancement driven by JavaScript (user-checkin-api.js) and are
// intentionally server-side static here so the first screen stays readable and
// navigable without JavaScript.
//
// 复用 sign 读模型（GET /api/sign/info 的 info() 形状）: SignInfo mirrors the
// subset of v11 SignInService::info() this template renders — signed_today /
// serial_days / checkin_points / milestones (each: id/name/days/points/claimed/
// claimable). signed_dates (本月签到日历) and milestone icon/description/achieved
// are not rendered by checkin.twig and are intentionally omitted; the integrator
// maps GET /api/sign/info 1:1 into the fields the page renders.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package likewise performs no
//     cache read/write; the renderer is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 数据源：GET /user/checkin 的 sign 数据来自 GET /api/sign/info（D18
//     SignInService::info），member 摘要（points/portrait）来自 08-member 身份
//     信封；游客不传 sign（UserCheckin::optionalLogin() 返回 null 时模板走
//     「登录后签到 / 登录后查看签到里程碑」分支）。由整合人映射到本包 Page。
//  2. 左栏导航：v11 _user_layout.twig 的左栏由 user-left-nav.js 渲染并按
//     data-social-current-uid 填充，本切片只保留 Nav []page.Item 直链与退出项，
//     由整合人按登录态填充（游客给登录/注册链接，会员给完整导航）。
//  3. render.Render 的 embed 通配不递归 templates/default/html-user-checkin-twig/
//     *.html，本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让
//     内部页面 API 直接调用本包的 Render。
//  4. 签到提交、里程碑领取、头像 onerror 回落与 data-lang/data-lang-vars 文案
//     是 JS 渐进增强，需要整合人接上前台内部 API 与主题脚本。
package usercheckin

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// Fixed v11 asset paths and title fallbacks from theme/default/html/user/
// checkin.twig. They are trusted theme constants, not user data.
const (
	// DefaultAvatar is checkin.twig _hero_default_avatar.
	DefaultAvatar = "/theme/default/images/member/touxiang.png"
	// CoinImg is the hero coin icon and milestone coin image src.
	CoinImg = "/theme/default/images/recharge/recharge-coin.png"
	// CheckIcon is the claimed-milestone check image src.
	CheckIcon = "/theme/default/images/checkin/milestone-check.png"

	// DefaultCheckinTitle is theme_lang('title_user_checkin', '每日签到').
	DefaultCheckinTitle = "每日签到"
	// DefaultCenterTitle is theme_lang('title_user_center', '会员中心').
	DefaultCenterTitle = "会员中心"
)

//go:embed checkin.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "checkin.html"))

// SignInfo mirrors the subset of v11 SignInService::info() (GET /api/sign/info)
// that checkin.twig renders: signed_today / serial_days / checkin_points /
// milestones. Every field reaches the browser via html/template contextual
// escaping.
type SignInfo struct {
	// SignedToday is whether the member already checked in today (v11
	// signed_today); drives the CTA done state.
	SignedToday bool `json:"signed_today"`
	// SerialDays is the current consecutive streak (v11 serial_days).
	SerialDays int `json:"serial_days"`
	// CheckinPoints is the daily sign-in reward (v11 checkin_points, the
	// config sign.checkin_points default 5), shown in the rules list.
	CheckinPoints int `json:"checkin_points"`
	// Milestones is the milestone list ordered by the integrator (v11
	// milestoneStatuses(): sort asc then days asc).
	Milestones []Milestone `json:"milestones,omitempty"`
}

// Milestone is one sign milestone (v11 milestoneStatuses(): id/name/days/
// points/claimed/claimable). icon/description/achieved are not rendered by
// checkin.twig and are omitted; claimable already folds in achieved
// (claimable == achieved && !claimed).
type Milestone struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Days   int    `json:"days"`
	Points int    `json:"points"`
	// Claimed is v11 milestoneStatuses() claimed.
	Claimed bool `json:"claimed"`
	// Claimable is v11 milestoneStatuses() claimable == achieved && !claimed.
	Claimable bool `json:"claimable"`
}

// Status mirrors v11 _status = claimed ? 2 : (claimable ? 1 : 0).
func (m Milestone) Status() int {
	if m.Claimed {
		return 2
	}
	if m.Claimable {
		return 1
	}
	return 0
}

// captionParts splits Name by the decimal string of Days, mirroring v11
// m.name|split(m.days as string). ok is true only when the name embeds the day
// number exactly once (the 2-part split the caption highlights).
func (m Milestone) captionParts() (before, after string, ok bool) {
	if m.Name == "" {
		return "", "", false
	}
	parts := strings.Split(m.Name, strconv.Itoa(m.Days))
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// CaptionSplits reports whether the name embeds the day number (v11
// _cap|length == 2).
func (m Milestone) CaptionSplits() bool {
	_, _, ok := m.captionParts()
	return ok
}

// CaptionBefore returns the caption text before the highlighted day number;
// empty when the name does not embed the day number.
func (m Milestone) CaptionBefore() string {
	b, _, ok := m.captionParts()
	if !ok {
		return ""
	}
	return b
}

// CaptionAfter returns the caption text after the highlighted day number;
// empty when the name does not embed the day number.
func (m Milestone) CaptionAfter() string {
	_, a, ok := m.captionParts()
	if !ok {
		return ""
	}
	return a
}

// LangVars returns the JSON payload for v11 data-lang-vars
// ({name: m.name}|json_encode). html/template then escapes the double quotes in
// the attribute context, so the browser decodes the same object JS reads.
func (m Milestone) LangVars() string {
	b, _ := json.Marshal(map[string]string{"name": m.Name})
	return string(b)
}

// Member is the logged-in member summary rendered by the checkin hero (v11
// user.portrait / user.points). Portrait is the integrator-resolved avatar URL
// (v11 img_url filter applied); empty renders the default avatar.
type Member struct {
	Portrait string `json:"portrait,omitempty"`
	Points   int    `json:"points"`
}

// Page renders GET /user/checkin. The page is reachable by guests: when Sign is
// nil the template renders the guest branch (登录后签到 / 登录后查看签到里程碑
// / 每日签到可获得金币…), otherwise the member branch. It has no Canonical
// field — see the package doc.
type Page struct {
	// SiteName is site.name, the document <title> suffix (v11 title block
	// "每日签到 - 会员中心 - site.name").
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 每日签到 - 会员中心 -
	// site.name, the internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// User is the logged-in member summary (points/portrait); nil renders the
	// guest hero (0 points, default avatar).
	User *Member `json:"user,omitempty"`
	// Sign is the sign info (GET /api/sign/info); nil renders the guest branch.
	// When non-nil, User is also non-nil (v11 UserCheckin::checkin() only fills
	// sign when optionalLogin() returned a member).
	Sign *SignInfo `json:"sign,omitempty"`
}

// IsSignedIn reports whether the page has member+sign data (v11 _sign is not
// null).
func (p Page) IsSignedIn() bool { return p.Sign != nil }

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "每日签到 - 会员中心 - site.name" (v11 title block).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := DefaultCheckinTitle + " - " + DefaultCenterTitle
	if p.SiteName != "" {
		t += " - " + p.SiteName
	}
	return t
}

// HeroPortrait returns the avatar src (v11: non-empty _hero_portrait wins via
// img_url, otherwise the default avatar).
func (p Page) HeroPortrait() string {
	if p.User != nil && p.User.Portrait != "" {
		return p.User.Portrait
	}
	return DefaultAvatar
}

// HeroPoints returns the hero balance (v11 user.points|default(0)).
func (p Page) HeroPoints() int {
	if p.User == nil {
		return 0
	}
	return p.User.Points
}

// SerialDays returns the streak number (v11 _serial, 0 for guests).
func (p Page) SerialDays() int {
	if p.Sign == nil {
		return 0
	}
	return p.Sign.SerialDays
}

// CheckinPoints returns the daily sign-in points (v11 _points, 0 for guests).
func (p Page) CheckinPoints() int {
	if p.Sign == nil {
		return 0
	}
	return p.Sign.CheckinPoints
}

// SignedToday reports whether the member already checked in today (v11
// _sign.signed_today).
func (p Page) SignedToday() bool {
	return p.Sign != nil && p.Sign.SignedToday
}

// HasMilestones reports whether milestone data is available to render (v11
// _mile is not empty).
func (p Page) HasMilestones() bool {
	return p.Sign != nil && len(p.Sign.Milestones) > 0
}

// MilestoneBands groups the member's milestones into bands of up to three,
// mirroring v11 _mile|batch(3).
func (p Page) MilestoneBands() [][]Milestone {
	if !p.HasMilestones() {
		return nil
	}
	ms := p.Sign.Milestones
	bands := make([][]Milestone, 0, (len(ms)+2)/3)
	for i := 0; i < len(ms); i += 3 {
		end := i + 3
		if end > len(ms) {
			end = len(ms)
		}
		bands = append(bands, ms[i:end])
	}
	return bands
}

// NextMilestone returns the first milestone with days > serial (v11 _next).
func (p Page) NextMilestone() *Milestone {
	if p.Sign == nil {
		return nil
	}
	for i := range p.Sign.Milestones {
		if p.Sign.Milestones[i].Days > p.Sign.SerialDays {
			return &p.Sign.Milestones[i]
		}
	}
	return nil
}

// NextGap returns next.days - serial (v11 _next.days - _serial), 0 when there
// is no next milestone.
func (p Page) NextGap() int {
	n := p.NextMilestone()
	if n == nil {
		return 0
	}
	return n.Days - p.SerialDays()
}

// MaxMilestoneDays returns the largest milestone days (v11 _max_days), 0 when
// there are none.
func (p Page) MaxMilestoneDays() int {
	if p.Sign == nil {
		return 0
	}
	max := 0
	for _, m := range p.Sign.Milestones {
		if m.Days > max {
			max = m.Days
		}
	}
	return max
}

// CycleResetDay returns _max_days + 1 (v11 rules list「第 N 天起从第 1 天重新
// 计数」).
func (p Page) CycleResetDay() int { return p.MaxMilestoneDays() + 1 }

// Render executes the default theme 每日签到 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "checkin.html", p)
}
