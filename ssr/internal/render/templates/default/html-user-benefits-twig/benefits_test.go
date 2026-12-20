package userbenefits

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

func vipPage() Page {
	return Page{
		SiteName: "默认站",
		Title:    "我的权益 - 默认站",
		Nav: []page.Item{
			{Title: "我的资料", URL: "/user/info"},
			{Title: "消息中心", URL: "/user/notify"},
		},
		User: User{
			GroupID:   3,
			GroupName: "VIP会员",
			VipEndAt:  "2026-12-31 23:59:59",
		},
	}
}

// TestRenderVIPBranch locks the logged-in paid-group first screen: the VIP hero
// (PLUS + group name + 有效期：2026-12-31 到期), the quick cards in the
// --in-hero variant, and no guest branch.
func TestRenderVIPBranch(t *testing.T) {
	got := render(t, vipPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<body class="user-benefits-page">`) {
		t.Errorf("v11 body class user-benefits-page missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="co-right co-hi user-benefits">`) {
		t.Errorf("v11 co-right co-hi user-benefits content wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-benefits__hero user-benefits__hero--vip">`) {
		t.Errorf("VIP hero branch missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="user-benefits__hero-plus">PLUS</span>`) {
		t.Errorf("VIP PLUS badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="user-benefits__hero-tier-name">VIP会员</span>`) {
		t.Errorf("VIP group name missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="user_benefits_hero_vip_title">专属权益已全部解锁`) {
		t.Errorf("VIP kicker missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-31") || !strings.Contains(got, `data-lang="user_expire">到期`) {
		t.Errorf("VIP expiry meta missing (expected 有效期：2026-12-31 到期):\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-benefits__quick user-benefits__quick--in-hero">`) {
		t.Errorf("VIP quick cards must use --in-hero variant:\n%s", got)
	}
	if strings.Contains(got, "user-benefits__hero--guest") {
		t.Errorf("VIP branch must not render the guest hero:\n%s", got)
	}
	if strings.Contains(got, "user-benefits__quick--standalone") {
		t.Errorf("VIP branch must not render the standalone quick deck:\n%s", got)
	}
	if strings.Contains(got, `href="/user/upgrade"`) {
		t.Errorf("VIP branch must not render the guest upgrade CTA:\n%s", got)
	}
}

// TestRenderFreeGroupBranch locks the free-group (non-VIP) first screen: the
// guest hero (开通会员享专属权益 + 去开通VIP CTA) and the quick cards in the
// --standalone variant, with no VIP tier/expiry markup.
func TestRenderFreeGroupBranch(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		User:     User{GroupID: 2, GroupName: "默认会员"},
	})

	if !strings.Contains(got, `<div class="user-benefits__hero user-benefits__hero--guest">`) {
		t.Errorf("guest hero branch missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="user_benefits_hero_guest_title">开通会员享专属权益`) {
		t.Errorf("guest hero kicker missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="user-benefits__hero-cta" href="/user/upgrade" data-lang="user_benefits_cta_upgrade">去开通VIP</a>`) {
		t.Errorf("guest upgrade CTA missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-benefits__quick user-benefits__quick--standalone">`) {
		t.Errorf("free-group quick cards must use --standalone variant:\n%s", got)
	}
	if strings.Contains(got, "user-benefits__hero--vip") {
		t.Errorf("free-group branch must not render the VIP hero:\n%s", got)
	}
	if strings.Contains(got, "user-benefits__hero-plus") || strings.Contains(got, "user_expire") {
		t.Errorf("free-group branch must not render VIP tier/expiry markup:\n%s", got)
	}
}

// TestRenderNoDLBLDRNO locks the v11 structural guarantee that #left and #right
// render WITHOUT the dl-bl / dr-no classes (those are only set by
// user/index.twig; a sub-page carrying them would keep the left rail visible
// and hide the benefits content on narrow screens).
func TestRenderNoDLBLDRNO(t *testing.T) {
	got := render(t, vipPage())

	if !strings.Contains(got, `<div id="left">`) {
		t.Errorf("bare #left container missing:\n%s", got)
	}
	if !strings.Contains(got, `<div id="right">`) {
		t.Errorf("bare #right container missing:\n%s", got)
	}
	if strings.Contains(got, "dl-bl") {
		t.Errorf("#left must not carry the dl-bl class (member home page only):\n%s", got)
	}
	if strings.Contains(got, "dr-no") {
		t.Errorf("#right must not carry the dr-no class (member home page only):\n%s", got)
	}
	if strings.Contains(got, `id="left" class`) {
		t.Errorf("#left must have no class attribute:\n%s", got)
	}
	if strings.Contains(got, `id="right" class`) {
		t.Errorf("#right must have no class attribute:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen locks the no-JS contract: no <script>, no
// javascript: URL, no canonical and no cache instrumentation.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, vipPage())

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("no-JS shell must not emit javascript: URLs:\n%s", got)
	}
	noCanonical(t, got)
}

// TestRenderQuickCards locks the three v11 quick-entry cards (金币充值/每日
// 签到/分享推广) with their hrefs, light/dark image pairs (keeping the v11
// "-balck" spelling) and hint modifiers.
func TestRenderQuickCards(t *testing.T) {
	got := render(t, vipPage())

	for _, want := range []string{
		`<a class="user-benefits__quick-card" href="/user/buy">`,
		`<a class="user-benefits__quick-card" href="/user/checkin">`,
		`<a class="user-benefits__quick-card" href="/user/invite">`,
		`<img class="member-quick-ico member-quick-ico--light" src="/theme/default/images/user/ic_1@2x.png" width="48" height="48" decoding="async" alt="">`,
		`<img class="member-quick-ico member-quick-ico--dark" src="/theme/default/images/user/ic_1@2x-balck.png" width="48" height="48" decoding="async" alt="">`,
		`<img class="member-quick-ico member-quick-ico--light" src="/theme/default/images/user/ic_2@2x.png" width="48" height="48" decoding="async" alt="">`,
		`<img class="member-quick-ico member-quick-ico--dark" src="/theme/default/images/user/ic_3@2x-balck.png" width="48" height="48" decoding="async" alt="">`,
		`<span class="user-benefits__quick-title" data-lang="user_quick_recharge_title">金币充值</span>`,
		`<span class="user-benefits__quick-hint user-benefits__quick-hint--accent" data-lang="user_quick_recharge_hint">最高送20%</span>`,
		`<span class="user-benefits__quick-title" data-lang="user_quick_sign_title">每日签到</span>`,
		`<span class="user-benefits__quick-hint user-benefits__quick-hint--warm" data-lang="user_quick_sign_hint">天天领金币</span>`,
		`<span class="user-benefits__quick-title" data-lang="user_quick_share_title">分享推广</span>`,
		`<span class="user-benefits__quick-hint user-benefits__quick-hint--warm" data-lang="user_quick_share_hint">邀请好友领VIP</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("quick card markup missing:\n  want: %s\n%s", want, got)
		}
	}
	if strings.Count(got, `class="user-benefits__quick-card"`) != 3 {
		t.Errorf("expected exactly 3 quick cards, got %d:\n%s", strings.Count(got, `class="user-benefits__quick-card"`), got)
	}
}

// TestRenderSections locks the three benefit sections (观影特权/播放体验/功能
// 权益) with their ids, section heads and exactly four cells each (12 total).
func TestRenderSections(t *testing.T) {
	got := render(t, vipPage())

	for _, want := range []string{
		`<section class="user-benefits__section" aria-labelledby="ub-sec-watch">`,
		`<div class="user-benefits__section-head" id="ub-sec-watch">`,
		`<span data-lang="user_benefits_section_watch">观影特权</span>`,
		`<section class="user-benefits__section" aria-labelledby="ub-sec-play">`,
		`<div class="user-benefits__section-head" id="ub-sec-play">`,
		`<span data-lang="user_benefits_section_playback">播放体验</span>`,
		`<section class="user-benefits__section" aria-labelledby="ub-sec-feat">`,
		`<div class="user-benefits__section-head" id="ub-sec-feat">`,
		`<span data-lang="user_benefits_section_features">功能权益</span>`,
		`<span class="user-benefits__cell-title" data-lang="user_benefits_item_01_title">全站影视免费观看</span>`,
		`<span class="user-benefits__cell-desc" data-lang="user_benefits_item_04_desc">平台独播内容仅会员可看</span>`,
		`<span class="user-benefits__cell-title" data-lang="user_benefits_item_08_title">倍速播放</span>`,
		`<span class="user-benefits__cell-desc" data-lang="user_benefits_item_12_desc">记录实时同步</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("section markup missing:\n  want: %s\n%s", want, got)
		}
	}

	if n := strings.Count(got, `<section class="user-benefits__section"`); n != 3 {
		t.Errorf("expected 3 sections, got %d:\n%s", n, got)
	}
	if n := strings.Count(got, `<div class="user-benefits__cell">`); n != 12 {
		t.Errorf("expected 12 benefit cells, got %d:\n%s", n, got)
	}
	if n := strings.Count(got, `<span class="user-benefits__check" aria-hidden="true"></span>`); n != 12 {
		t.Errorf("expected 12 benefit check icons, got %d:\n%s", n, got)
	}
}

// TestRenderNotes locks the 会员权益说明 notes block and its three items.
func TestRenderNotes(t *testing.T) {
	got := render(t, vipPage())

	for _, want := range []string{
		`<p class="user-benefits__notes-title" data-lang="user_benefits_note_title">会员权益说明</p>`,
		`<li data-lang="user_benefits_note_1">部分影片因版权限制暂不可观看</li>`,
		`<li data-lang="user_benefits_note_2">权益内容以实际开通为准</li>`,
		`<li data-lang="user_benefits_note_3">如有问题请联系客服</li>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notes markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderMobileNavHeader locks the m-nav fallback header: the back arrow
// (literal iconfont entity preserved) and the data-lang page title.
func TestRenderMobileNavHeader(t *testing.T) {
	got := render(t, vipPage())

	if !strings.Contains(got, `<a href="/user/index" class="btn-left"><i class="iconfont ico-right">&#xe625;</i></a>`) {
		t.Errorf("m-nav back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mb-title" data-lang="user_benefits_page_title">我的权益</span>`) {
		t.Errorf("m-nav title missing:\n%s", got)
	}
}

// TestRenderVIPExpiryOmittedWhenEmpty locks the v11 `{% if _vip_end_day %}`:
// a VIP member without vip_end_at omits the 有效期 meta line.
func TestRenderVIPExpiryOmittedWhenEmpty(t *testing.T) {
	got := render(t, Page{
		User: User{GroupID: 3, GroupName: "VIP会员"},
	})

	if !strings.Contains(got, "user-benefits__hero--vip") {
		t.Errorf("VIP hero must still render without an expiry:\n%s", got)
	}
	if strings.Contains(got, "user-benefits__hero-meta") {
		t.Errorf("empty vip_end_at must omit the 有效期 meta line:\n%s", got)
	}
	if strings.Contains(got, "user_expire") {
		t.Errorf("empty vip_end_at must not render the 到期 marker:\n%s", got)
	}
}

// TestRenderLeftNavAndLogout locks the server-rendered left navigation and the
// logout link (benefits is login-gated, so the logout link is always present).
func TestRenderLeftNavAndLogout(t *testing.T) {
	got := render(t, vipPage())

	if !strings.Contains(got, `<nav class="mac-user-left-nav" aria-label="会员中心导航">`) {
		t.Errorf("left nav container missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/info">我的资料</a>`) {
		t.Errorf("left nav item missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="logout-item"><a class="logout-link" href="/user/logout">退出账号</a></li>`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderEscapesContent locks the escaping contract: the group name, expiry,
// site name, title and nav items are escaped, no raw markup surfaces, and
// unsafe URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `合成 <站点> & "名"`,
		Title:    `我的权益 <x> & "t"`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		User: User{
			GroupID:   3,
			GroupName: `VIP <b>会员</b> & "高级"`,
			VipEndAt:  `2026-12-31 <i>23:59:59</i>`,
		},
	})

	const escTitle = "我的权益 &lt;x&gt; &amp; &#34;t&#34;"
	if !strings.Contains(got, "<title>"+escTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>会员</b>") || strings.Contains(got, "<b>资料</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "VIP &lt;b&gt;会员&lt;/b&gt; &amp; &#34;高级&#34;") {
		t.Errorf("escaped group name missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// vip_end_at is a datetime; the date part (first 10 chars) still renders
	// even when the value carries markup-looking tail content, escaped.
	if strings.Contains(got, "<i>") {
		t.Errorf("expiry markup was not escaped:\n%s", got)
	}
}

// TestDocumentTitle locks the <title> resolution: the API-resolved Title wins,
// otherwise 我的权益 - site.name, and 我的权益 alone when SiteName is empty.
func TestDocumentTitle(t *testing.T) {
	if got := (Page{}).DocumentTitle(); got != "我的权益" {
		t.Errorf("DocumentTitle() empty = %q, want 我的权益", got)
	}
	if got := (Page{SiteName: "默认站"}).DocumentTitle(); got != "我的权益 - 默认站" {
		t.Errorf("DocumentTitle() with site name = %q, want 我的权益 - 默认站", got)
	}
	if got := (Page{SiteName: "默认站", Title: "我的权益 - 默认站"}).DocumentTitle(); got != "我的权益 - 默认站" {
		t.Errorf("DocumentTitle() with resolved title = %q, want passthrough", got)
	}
}

// TestIsVIP locks the paid-group threshold (group_id >= 3) mirrored from v11
// benefits.twig `_gid >= 3`.
func TestIsVIP(t *testing.T) {
	for id, want := range map[int]bool{0: false, 1: false, 2: false, 3: true, 4: true, 99: true} {
		if got := (User{GroupID: id}).IsVIP(); got != want {
			t.Errorf("User{GroupID:%d}.IsVIP() = %v, want %v", id, got, want)
		}
	}
}

// TestVipEndDay locks the character-based date slice (v11 slice(0,10)): a full
// datetime yields the first 10 characters, a short value is returned whole, an
// empty value is empty, and a non-ASCII value is never cut mid-rune.
func TestVipEndDay(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2026-12-31 23:59:59", "2026-12-31"},
		{"2026-12-31", "2026-12-31"},
		{"", ""},
		{"短", "短"},
		{"一二三四五六七八九十多余", "一二三四五六七八九十"},
	}
	for _, c := range cases {
		if got := (User{VipEndAt: c.in}).VipEndDay(); got != c.want {
			t.Errorf("VipEndDay(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/benefits and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站",
		Title:    "我的权益 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		User: User{
			GroupID:   3,
			GroupName: "VIP会员",
			VipEndAt:  "2026-12-31 23:59:59",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"我的权益 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"user":{"group_id":3,"group_name":"VIP会员","vip_end_at":"2026-12-31 23:59:59"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestUserJSONContract locks the user summary wire keys (group_id/group_name/
// vip_end_at) that the internal page API adapter maps from
// UserProfileService::summary() primary_group.id/name and vip_end_at.
func TestUserJSONContract(t *testing.T) {
	b, err := json.Marshal(User{GroupID: 3, GroupName: "VIP会员", VipEndAt: "2026-12-31 23:59:59"})
	if err != nil {
		t.Fatalf("marshal User: %v", err)
	}
	if string(b) != `{"group_id":3,"group_name":"VIP会员","vip_end_at":"2026-12-31 23:59:59"}` {
		t.Errorf("User JSON keys diverge from v11 summary():\n got: %s", b)
	}

	// vip_end_at is omitempty: a free group without an expiry drops the key.
	b2, err := json.Marshal(User{GroupID: 2, GroupName: "默认会员"})
	if err != nil {
		t.Fatalf("marshal User: %v", err)
	}
	if string(b2) != `{"group_id":2,"group_name":"默认会员"}` {
		t.Errorf("empty vip_end_at must be omitted:\n got: %s", b2)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("benefits.html"), the name the internal page API must dispatch to
// once the embed glob includes templates/default/html-user-benefits-twig/*.
func TestTemplateName(t *testing.T) {
	if templates.Lookup("benefits.html") == nil {
		t.Errorf("Lookup(benefits.html) is nil")
	}
}
