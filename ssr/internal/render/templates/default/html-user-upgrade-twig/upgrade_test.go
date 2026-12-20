package userupgrade

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

func fullPage() Page {
	return Page{
		SiteName: "默认站",
		Title:    "升级会员组 - 默认站",
		Lang:     "zh-Hans",
		Nav: []page.Item{
			{Title: "我的资料", URL: "/user/info"},
			{Title: "充值中心", URL: "/user/buy"},
		},
		IsLogin: true,
		Groups: []Group{
			{ID: 3, GroupID: 3, Name: "月会员", GroupName: "月会员",
				PointsDay: 10, PointsWeek: 60, PointsMonth: 200, PointsYear: 2000},
			{ID: 4, GroupID: 4, Name: "年会员", GroupName: "年会员",
				PointsDay: 0, PointsWeek: 0, PointsMonth: 0, PointsYear: 0},
		},
	}
}

// TestRenderUpgradeNoJSFirstScreen locks the document shell: a standalone HTML
// document with the v11 body attrs (id=upgrade + the three body-* classes), the
// member-wrap root attrs (data-is-login etc.), no <script> dependency and no
// canonical link (member-center pages never emit one).
func TestRenderUpgradeNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>升级会员组 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body id="upgrade" class="body-recharge-buy body-buy-upgrade-combo body-buy-upgrade-tab-upgrade">`) {
		t.Errorf("v11 body attrs missing:\n%s", got)
	}
	if !strings.Contains(got, `class="member-wrap member-wrap-bg member-wrap--user-upgrade"`) {
		t.Errorf("member-wrap root class missing:\n%s", got)
	}
	if !strings.Contains(got, `data-is-login="1"`) {
		t.Errorf("data-is-login=1 missing for a logged-in user:\n%s", got)
	}
	for _, want := range []string{
		`data-url-login="/user/login"`,
		`data-url-user-upgrade="/user/upgrade"`,
		`data-url-recharge-config="/api/trade/pay-config"`,
		`data-url-buy="/api/trade/orders"`,
		`data-url-upgrade-data="/api/trade/upgrade-data"`,
		`data-url-benefits="/user/benefits"`,
		`data-path-tpl="/theme/default/"`,
		`data-recharge-img-base="/theme/default/images/recharge/"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("member-wrap root attr missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderUpgradeGuestDataIsLogin locks the guest branch: the page is
// guest-accessible (issue #1300), so IsLogin=false renders data-is-login="0".
func TestRenderUpgradeGuestDataIsLogin(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Groups: fullPage().Groups})

	if !strings.Contains(got, `data-is-login="0"`) {
		t.Errorf("data-is-login=0 missing for a guest:\n%s", got)
	}
	if strings.Contains(got, `data-is-login="1"`) {
		t.Errorf("guest must not render data-is-login=1:\n%s", got)
	}
}

// TestRenderUpgradeRechargePanel locks the recharge (充值) panel markup: the
// tab bar, the quick-amount cards (50/100/200/500 with the 200 hot ribbon), the
// custom amount input, the tips line and the 确认充值 button.
func TestRenderUpgradeRechargePanel(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<nav class="user-buy-upgrade-tabs" role="tablist" aria-label="充值与会员" data-aria-label="ui_01fcd16a0f">`,
		`class="user-buy-upgrade-tabs__tab user-buy-upgrade-tabs__tab--recharge" data-mac-buy-upgrade-tab="recharge">充值`,
		`class="user-buy-upgrade-tabs__tab user-buy-upgrade-tabs__tab--upgrade" data-mac-buy-upgrade-tab="upgrade">升级VIP`,
		`<div class="amount-card" data-amount="50" role="button" tabindex="0">`,
		`<div class="amount-card" data-amount="100" role="button" tabindex="0">`,
		`<div class="amount-card amount-card--hot" data-amount="200" role="button" tabindex="0">`,
		`<img class="amount-card__ribbon" src="/theme/default/images/recharge/recharge-ribbon-hot.png" width="48" height="48" alt="" />`,
		`<div class="amount-card" data-amount="500" role="button" tabindex="0">`,
		`<input type="text" maxlength="8" name="price" id="price_input" value="" class="recharge-amount-field" placeholder="请输入金额" data-placeholder="ui_d594b77a5f" inputmode="decimal" autocomplete="off">`,
		`<span data-lang="string_auth_loading" id="buy_recharge_tips">加载中...</span>`,
		`<button data-lang="ui_e8e7bc89ef" type="button" id="btn_submit_pay" class="submit-btn recharge-confirm-btn">确认充值</button>`,
		`<span data-lang="user_syjf">剩余金币</span>：<strong id="buy_user_points">--</strong>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("recharge panel markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderUpgradeHeroPanel locks the 升级VIP hero panel markup: the dark
// overview card, the hero title/sub, the 到期时间/会员等级 metrics and the hint
// line.
func TestRenderUpgradeHeroPanel(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<span data-lang="string_user_upgrade_hero_title_l1" class="upgrade-dark-card__title-line">解锁更多专属权益</span>`,
		`<span data-lang="string_user_upgrade_hero_title_l2" class="upgrade-dark-card__title-line">选择下方套餐立即升级</span>`,
		`<p data-lang="string_user_upgrade_hero_sub" class="overview-sub upgrade-dark-card__sub">支持金币开通，金币不足时可直接充值并完成支付</p>`,
		`<img src="/theme/default/images/upgrade/upgrade-hero.png" width="140" height="120" alt="" decoding="async" />`,
		`<div class="metric-value metric-value-expire js-upgrade-metric-expire">--</div>`,
		`<div class="metric-value js-upgrade-metric-level">--</div>`,
		`<p data-lang="string_user_upgrade_hint" class="upgrade-hint-line__text">选择您需要的会员组及时长，直接购买开通会员权益</p>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("upgrade hero panel markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderUpgradeGroups locks the per-group plan deck: the group-block with
// data-group-id, the group-vip-chip name and the four tier cards
// (包天/包周/包月/包年) with their data-id/data-name/data-points/data-long
// attributes, the 金币 pricing and the 免费开通 free tier.
func TestRenderUpgradeGroups(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="group-block" data-group-id="3">`) {
		t.Errorf("group-block for id=3 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="group-vip-chip__text">月会员</span>`) {
		t.Errorf("group name chip missing:\n%s", got)
	}
	// Month tier (200 points) with data-long=month.
	if !strings.Contains(got, `data-id="3" data-name="月会员" data-points="200" data-long="month"`) {
		t.Errorf("month tier attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_user_by" class="plan-tag">包月</span>`) ||
		!strings.Contains(got, `<span data-lang="string_user_bt" class="plan-tag">包天</span>`) ||
		!strings.Contains(got, `<span data-lang="string_user_bz" class="plan-tag">包周</span>`) ||
		!strings.Contains(got, `<span data-lang="string_user_bn" class="plan-tag">包年</span>`) {
		t.Errorf("tier tags missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="point-money">200<span data-lang="string_jf" class="point-money__unit">金币</span></span>`) {
		t.Errorf("paid month tier price missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="plan-ribbon plan-ribbon--hot" src="/theme/default/images/upgrade/ribbon-hot.png" width="52" height="52" alt="" decoding="async" />`) {
		t.Errorf("month hot ribbon missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="plan-ribbon plan-ribbon--value" src="/theme/default/images/upgrade/ribbon-value.png" width="52" height="52" alt="" decoding="async" />`) {
		t.Errorf("year value ribbon missing:\n%s", got)
	}
}

// TestRenderUpgradeSelectVipFirstGroup locks v11 `loop.first`: only the first
// group's 包月 (data-index=2) card carries the select-vip class.
func TestRenderUpgradeSelectVipFirstGroup(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<li data-index="2" class="shengji-item select-vip">`) {
		t.Errorf("first group month card must carry select-vip:\n%s", got)
	}
	// Exactly one select-vip across two groups: only the first group's month
	// card (v11 `loop.first`).
	if n := strings.Count(got, "select-vip"); n != 1 {
		t.Errorf("select-vip count = %d, want 1:\n%s", n, got)
	}
}

// TestRenderUpgradeFreeTier locks v11 `pday == 0`: a zero-points tier renders
// 免费开通 with the is-free classes instead of a numeric 金币 price, both in the
// body and in the foot pill.
func TestRenderUpgradeFreeTier(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Groups:   []Group{{ID: 4, GroupID: 4, GroupName: "体验组", PointsDay: 0}},
	})

	if !strings.Contains(got, `<p class="point point--stack is-free"><span data-lang="ui_61de5a3256" class="point-money">免费开通</span></p>`) {
		t.Errorf("free tier body missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="point-pill is-free">0<span data-lang="string_jf">金币</span></span>`) {
		t.Errorf("free tier foot pill missing:\n%s", got)
	}
	if strings.Contains(got, `<span class="point-money">0<span`) {
		t.Errorf("free tier must not render a numeric 0 price:\n%s", got)
	}
}

// TestRenderUpgradeEmptyState locks the v11 `{% else %}` branch: no groups
// renders 暂无可购买的会员套餐 instead of the deck, still without JS.
func TestRenderUpgradeEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<p data-lang="string_upgrade_no_plans" class="upgrade-groups-loading js-upgrade-groups-loading text_muted">暂无可购买的会员套餐</p>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `class="group-block"`) {
		t.Errorf("empty state must not render a group block:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderUpgradeEscaping locks the escaping contract: the group name is
// escaped in text and in the data-name attribute, no raw markup surfaces, and
// no javascript: URL is emitted (the v11 javascript:; no-op links are
// neutralized to #).
func TestRenderUpgradeEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `默认 <站> & "site"`,
		Title:    `合成 <会员> "升级" & 详情`,
		Groups: []Group{{
			ID: 3, GroupID: 3, GroupName: `VIP<会员>"名"&称`,
			PointsMonth: 200,
		}},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL must never be emitted:\n%s", got)
	}
	if strings.Contains(got, `<span class="group-vip-chip__text">VIP<会员>`) {
		t.Errorf("group name raw markup not escaped in text:\n%s", got)
	}
	if !strings.Contains(got, `<span class="group-vip-chip__text">VIP&lt;会员&gt;&#34;名&#34;&amp;称</span>`) {
		t.Errorf("escaped group name text missing:\n%s", got)
	}
	if !strings.Contains(got, `data-name="VIP&lt;会员&gt;&#34;名&#34;&amp;称"`) {
		t.Errorf("escaped group name in data-name attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>"+`合成 &lt;会员&gt; &#34;升级&#34; &amp; 详情`+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	// The grade links are neutralized to # (v11 javascript:;).
	if !strings.Contains(got, `<a class="grade" href="#" data-id="3"`) {
		t.Errorf("neutralized grade link missing:\n%s", got)
	}
}

// TestRenderUpgradeNavEscaped locks the left-nav escaping and that no
// canonical is emitted.
func TestRenderUpgradeNavEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险", URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>资料</b>") {
		t.Errorf("nav label markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe nav URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe nav URL not neutralized:\n%s", got)
	}
}

// TestRenderUpgradeTitleFallback locks the <title> fallback to SiteName when
// Title is empty, and the default zh-Hans lang.
func TestRenderUpgradeTitleFallback(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<title>默认站</title>`) {
		t.Errorf("title fallback to site name missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
}

// TestGroupIDAndNameFallback locks the v11 `group.group_id|default(group.id)`
// and `group.group_name|default(group.name)` fallbacks.
func TestGroupIDAndNameFallback(t *testing.T) {
	if got := (Group{ID: 9}).GID(); got != 9 {
		t.Errorf("GID() = %d, want 9 (id fallback)", got)
	}
	if got := (Group{ID: 9, GroupID: 3}).GID(); got != 3 {
		t.Errorf("GID() = %d, want 3 (group_id wins)", got)
	}
	if got := (Group{Name: "备用名"}).GName(); got != "备用名" {
		t.Errorf("GName() = %q, want 备用名 (name fallback)", got)
	}
	if got := (Group{Name: "备用名", GroupName: "正式名"}).GName(); got != "正式名" {
		t.Errorf("GName() = %q, want 正式名 (group_name wins)", got)
	}
}

// TestRenderUpgradeTemplateName locks the lookup name: ParseFS names the
// template by its base name ("upgrade.html"), the name the internal page API
// must dispatch to.
func TestRenderUpgradeTemplateName(t *testing.T) {
	if templates.Name() != "upgrade.html" {
		t.Errorf("template base name = %q, want %q", templates.Name(), "upgrade.html")
	}
	if templates.Lookup("upgrade.html") == nil {
		t.Errorf("Lookup(%q) is nil", "upgrade.html")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly
// without exposing a canonical field (member pages structurally cannot emit
// one).
func TestPageJSONRoundTripContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"升级会员组 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"},{"title":"充值中心","url":"/user/buy"}],"is_login":true,"groups":[{"id":3,"group_id":3,"name":"月会员","group_name":"月会员","points_day":10,"points_week":60,"points_month":200,"points_year":2000},{"id":4,"group_id":4,"name":"年会员","group_name":"年会员"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
