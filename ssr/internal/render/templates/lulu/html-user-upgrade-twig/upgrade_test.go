package userupgrade

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the upgrade page is a standalone HTML
// document with no <script> dependency and no canonical link (member pages are
// outside url_rule, 08-member.md E + G08).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Groups: []Group{
			{ID: 3, Name: "VIP会员", PointsMonth: 3000},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>升级会员 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	// The compact bar back link must point to /user/index (v11 is-previous).
	if !strings.Contains(got, `class="site-header__compact-button is-back is-previous" href="/user/index"`) {
		t.Errorf("compact-bar back link to /user/index missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">升级会员</strong>`) {
		t.Errorf("compact-bar title missing:\n%s", got)
	}
}

// TestRenderGuestBranch asserts the guest (nil User) branch: the VIP pass
// renders the 普通会员/未开通/0 defaults and the 去登录 hint (v11 issue #1300
// makes GET /user/upgrade guest-accessible).
func TestRenderGuestBranch(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Groups:   []Group{{ID: 3, Name: "VIP会员", PointsMonth: 3000}},
	})

	if !strings.Contains(got, `data-logged="0"`) {
		t.Errorf("guest wrapper data-logged=0 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-points="0"`) {
		t.Errorf("guest wrapper data-points=0 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-vip-active="0"`) {
		t.Errorf("guest wrapper data-vip-active=0 missing:\n%s", got)
	}
	for _, want := range []string{
		`>普通会员</strong>`,
		"未开通",
		"登录后可使用金币开通 · <a href=\"/user/login?redirect=/user/upgrade\">去登录</a>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("guest branch %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<button type="button" class="upgrade-checkout__submit" data-mine-upgrade-submit>立即开通</button>`) {
		t.Errorf("guest submit label must be 立即开通:\n%s", got)
	}
	// The VIP pass expiry must not claim an active membership.
	if strings.Contains(got, "到期") {
		t.Errorf("guest branch must not render a VIP expiry date:\n%s", got)
	}
}

// TestRenderMemberBranch asserts the logged-in member branch: tier, active
// expiry, points balance and the 立即续费 submit label for an active VIP.
func TestRenderMemberBranch(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		User: &User{
			ID:        42,
			Points:    1200,
			GroupName: "VIP会员",
			VipEndAt:  "2026-12-31 23:59:59",
			VipActive: true,
		},
		Groups: []Group{{ID: 3, Name: "VIP会员", PointsMonth: 3000, PointsYear: 30000}},
	})

	if !strings.Contains(got, `data-logged="1"`) {
		t.Errorf("member wrapper data-logged=1 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-points="1200"`) {
		t.Errorf("member wrapper data-points missing:\n%s", got)
	}
	if !strings.Contains(got, `data-vip-active="1"`) {
		t.Errorf("member wrapper data-vip-active=1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="vip-pass__tier" data-mine-upgrade-group>VIP会员</strong>`) {
		t.Errorf("member tier missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="vip-pass__expiry is-active" data-mine-upgrade-expire>2026-12-31 到期</span>`) {
		t.Errorf("member active expiry missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong data-mine-upgrade-points>1200</strong>`) {
		t.Errorf("member points balance missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mine-upgrade-submit>立即续费</button>`) {
		t.Errorf("active-VIP submit label must be 立即续费:\n%s", got)
	}
	// Logged-in member with pay enabled renders the recharge hint, not the login hint.
	if !strings.Contains(got, `金币不足？<a href="/user/buy">前往钱包充值</a>`) {
		t.Errorf("member recharge hint missing:\n%s", got)
	}
	if strings.Contains(got, "去登录") {
		t.Errorf("member branch must not render the guest 去登录 hint:\n%s", got)
	}
}

// TestRenderPlans asserts the per-group day/week/month/year plan cards: the
// month plan is featured (is-default + 推荐) only for the first group (v11
// loop.first), the year plan always carries 超值, and the data-* attributes
// carry the group id/name/pricing for the eventual JS wiring.
func TestRenderPlans(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Groups: []Group{
			{ID: 3, Name: "VIP会员", PointsDay: 100, PointsWeek: 600, PointsMonth: 3000, PointsYear: 30000},
			{ID: 4, Name: "至尊会员", PointsDay: 200, PointsWeek: 1200, PointsMonth: 6000, PointsYear: 60000},
		},
	})

	// Two group sections, each with a data-group-id.
	if !strings.Contains(got, `<section class="upgrade-plan-group" data-group-id="3">`) {
		t.Errorf("first group section missing:\n%s", got)
	}
	if !strings.Contains(got, `<section class="upgrade-plan-group" data-group-id="4">`) {
		t.Errorf("second group section missing:\n%s", got)
	}
	for _, want := range []string{
		`<h2 class="upgrade-plan-group__title">VIP会员</h2>`,
		`<h2 class="upgrade-plan-group__title">至尊会员</h2>`,
		`data-long="day"`, `data-long="week"`, `data-long="month"`, `data-long="year"`,
		`data-tag="日卡"`, `data-tag="周卡"`, `data-tag="月卡"`, `data-tag="年卡"`,
		`data-points="3000"`, `data-points="30000"`, `data-points="6000"`, `data-points="60000"`,
		"24 小时", "7 天", "30 天", "365 天",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan card %q missing:\n%s", want, got)
		}
	}
	// Featured (is-default + 推荐) applies only to the first group's month card.
	if n := strings.Count(got, `upgrade-plan-card is-default`); n != 1 {
		t.Errorf("is-default count = %d, want 1 (first group month only):\n%s", n, got)
	}
	if n := strings.Count(got, `>推荐<`); n != 1 {
		t.Errorf("推荐 chip count = %d, want 1:\n%s", n, got)
	}
	// The 超值 badge appears on every group's year card.
	if n := strings.Count(got, `upgrade-plan-card__chip--alt">超值`); n != 2 {
		t.Errorf("超值 chip count = %d, want 2:\n%s", n, got)
	}
	// The checkout footer renders once, with the cost/picked placeholders.
	if !strings.Contains(got, `<strong class="upgrade-checkout__name" data-mine-upgrade-picked>--</strong>`) {
		t.Errorf("checkout picked placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong data-mine-upgrade-cost>--</strong>`) {
		t.Errorf("checkout cost placeholder missing:\n%s", got)
	}
}

// TestRenderFreePlan asserts a zero-priced plan renders 免费 instead of the
// points number + unit (v11 `plan.pts == 0`).
func TestRenderFreePlan(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Groups:   []Group{{ID: 3, Name: "体验会员"}},
	})

	if !strings.Contains(got, `<strong>免费</strong>`) {
		t.Errorf("zero-priced plan must render 免费:\n%s", got)
	}
	if strings.Contains(got, `<strong>0</strong>`) {
		t.Errorf("zero-priced plan must not render a 0 points strong:\n%s", got)
	}
}

// TestRenderEmptyState asserts the no-groups empty state (暂无可购买的会员套餐)
// and that the checkout footer is omitted entirely (v11 `_groups|length` gate).
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "暂无可购买的会员套餐") {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, "请联系管理员在后台启用付费会员组并设置价格") {
		t.Errorf("empty-state description missing:\n%s", got)
	}
	if strings.Contains(got, "upgrade-checkout") {
		t.Errorf("checkout footer must be omitted when there are no groups:\n%s", got)
	}
	if strings.Contains(got, "upgrade-plan-card") {
		t.Errorf("plan cards must be omitted when there are no groups:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderPayDisabled asserts the pay_enabled=false branch: the 去充值 and
// 前往钱包充值 recharge entries are omitted and the 开通后即时生效 hint is
// shown instead (v11 `pay_enabled|default(true)`).
func TestRenderPayDisabled(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		User:       &User{ID: 7, GroupName: "普通会员"},
		PayEnabled: PayOff(),
		Groups:     []Group{{ID: 3, Name: "VIP会员", PointsMonth: 3000}},
	})

	if strings.Contains(got, "去充值") {
		t.Errorf("pay disabled must omit the 去充值 entry:\n%s", got)
	}
	if strings.Contains(got, "前往钱包充值") {
		t.Errorf("pay disabled must omit the 前往钱包充值 hint:\n%s", got)
	}
	if !strings.Contains(got, "开通后即时生效，权益与当前账号绑定") {
		t.Errorf("pay disabled hint missing:\n%s", got)
	}
}

// TestPayShownLocks the pay_enabled default: a nil pointer (not configured)
// defaults to shown, matching v11 pay_enabled|default(true).
func TestPayShown(t *testing.T) {
	if !(Page{}).PayShown() {
		t.Errorf("nil PayEnabled must default to shown")
	}
	if !(Page{PayEnabled: PayOn()}).PayShown() {
		t.Errorf("PayEnabled=true must be shown")
	}
	if (Page{PayEnabled: PayOff()}).PayShown() {
		t.Errorf("PayEnabled=false must be hidden")
	}
}

// TestEscapingUserContent asserts member-controlled and group strings are
// contextually escaped — a group name carrying markup must not emit raw tags,
// and an unsafe URL scheme is neutralized by html/template.
func TestEscapingUserContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `噜噜 <b>视频</b> & "伙伴"`,
		User: &User{
			ID:        1,
			GroupName: `<i>VIP</i>`,
		},
		Groups: []Group{{ID: 3, Name: `<script>alert(1)</script>`}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("group name injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>视频</b>") || strings.Contains(got, "<i>VIP</i>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "噜噜 &lt;b&gt;视频&lt;/b&gt; &amp; &#34;伙伴&#34;") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;i&gt;VIP&lt;/i&gt;`) {
		t.Errorf("escaped group tier missing:\n%s", got)
	}
	// The group name in the h2 and the data-name attribute must be escaped.
	if !strings.Contains(got, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("escaped group name missing:\n%s", got)
	}
}

// TestVipExpireTextAndDate locks the expiry resolution: an active VIP shows the
// date part + 到期 suffix; an inactive/guest VIP shows 未开通.
func TestVipExpireTextAndDate(t *testing.T) {
	active := Page{User: &User{VipEndAt: "2026-12-31 23:59:59", VipActive: true}}
	if got := active.VipExpireText(); got != "2026-12-31 到期" {
		t.Errorf("active VipExpireText = %q, want %q", got, "2026-12-31 到期")
	}
	if got := active.VipEndDate(); got != "2026-12-31" {
		t.Errorf("active VipEndDate = %q, want %q", got, "2026-12-31")
	}

	inactive := Page{User: &User{VipEndAt: "2026-12-31 23:59:59", VipActive: false}}
	if got := inactive.VipExpireText(); got != "未开通" {
		t.Errorf("inactive VipExpireText = %q, want %q", got, "未开通")
	}
	if got := (Page{}).VipExpireText(); got != "未开通" {
		t.Errorf("guest VipExpireText = %q, want %q", got, "未开通")
	}
	if got := (Page{User: &User{}}).VipEndDate(); got != "" {
		t.Errorf("empty VipEndAt VipEndDate = %q, want empty", got)
	}
	if got := datePart("2026-12-31"); got != "2026-12-31" {
		t.Errorf("datePart(2026-12-31) = %q", got)
	}
	if got := datePart("   "); got != "" {
		t.Errorf("datePart(whitespace) = %q, want empty", got)
	}
}

// TestDocumentTitleLocks the <title> composition rule (v11 block title):
// an explicit Title wins, otherwise "{PageTitle} - {SiteName}".
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{SiteName: "噜噜视频"}, "升级会员 - 噜噜视频"},
		{"page-title", Page{PageTitle: "会员升级", SiteName: "噜噜视频"}, "会员升级 - 噜噜视频"},
		{"no-site", Page{PageTitle: "会员升级"}, "会员升级"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu upgrade page: field names and a lossless round-trip.
func TestPageJSONContract(t *testing.T) {
	on := PayOn()
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "升级会员 - 噜噜视频",
		PageTitle:   "升级会员",
		Description: "示例描述",
		Lang:        "zh-Hans",
		User: &User{
			ID:        42,
			Points:    1200,
			GroupName: "VIP会员",
			VipEndAt:  "2026-12-31 23:59:59",
			VipActive: true,
		},
		Groups:     []Group{{ID: 3, Name: "VIP会员", PointsMonth: 3000, PointsYear: 30000}},
		PayEnabled: on,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"page_title":"升级会员"`,
		`"lang":"zh-Hans"`,
		`"user":{"id":42,"points":1200,"group_name":"VIP会员","vip_end_at":"2026-12-31 23:59:59","vip_active":true}`,
		`"groups":[{"id":3,"name":"VIP会员","points_month":3000,"points_year":30000}]`,
		`"pay_enabled":true`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty).
	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-user-upgrade-twig/*.
func TestTemplateName(t *testing.T) {
	if upgradeTmpl.Lookup("upgrade.html") == nil {
		t.Errorf("Lookup(upgrade.html) is nil")
	}
}
