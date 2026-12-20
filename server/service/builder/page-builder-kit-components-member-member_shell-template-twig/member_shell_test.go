package membershell

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// loggedInUser returns a logged-in user with a non-VIP group (group id 1).
func loggedInUser() User {
	return User{
		UserID:     42,
		UserName:   "测试用户",
		Group:      Group{GroupName: "普通会员", GroupID: "1"},
		UserPoints: 1234,
	}
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "member_shell" {
		t.Fatalf("ID = %q, want member_shell", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_member_shell" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("Category/Kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if got := m.Slots["body"]; got == nil {
		t.Fatalf("Slots must contain the body slot")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if got := m.Context.PageTypes; len(got) != 1 || got[0] != "member" {
		t.Fatalf("PageTypes = %v, want [member]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("schema prop count = %d, want 4", len(s))
	}

	title := s["title"]
	if title.Type != "string" || title.Trait != "title" {
		t.Fatalf("title schema = %+v", title)
	}
	if title.Default != "个人中心" {
		t.Fatalf("title default = %v, want 个人中心", title.Default)
	}

	showHub := s["show_hub"]
	if showHub.Type != "boolean" || showHub.Trait != "show_hub" {
		t.Fatalf("show_hub schema = %+v", showHub)
	}
	if showHub.Default != true {
		t.Fatalf("show_hub default = %v, want true", showHub.Default)
	}

	requireLogin := s["require_login"]
	if requireLogin.Type != "boolean" || requireLogin.Trait != "require_login" {
		t.Fatalf("require_login schema = %+v", requireLogin)
	}
	if requireLogin.Default != true {
		t.Fatalf("require_login default = %v, want true", requireLogin.Default)
	}

	active := s["active"]
	if active.Type != "string" || active.Trait != "member_active" {
		t.Fatalf("active schema = %+v", active)
	}
	if active.Default != "index" {
		t.Fatalf("active default = %v, want index", active.Default)
	}
}

// ---- logged-in hub (default) ----------------------------------------------

func TestRenderLoggedInHubDefault(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	out := render(t, cfg)

	if !strings.Contains(out, `class="pb-member-shell member-shell"`) {
		t.Fatalf("logged-in render missing shell wrapper: %q", out)
	}
	if strings.Contains(out, "pb-member-shell--guest") {
		t.Fatalf("logged-in render must not carry the guest modifier")
	}
	if !strings.Contains(out, `data-component="member_shell" data-member-active="index"`) {
		t.Fatalf("logged-in render missing data-component/data-member-active")
	}

	// header: hub branch back link points to maccms.path ("/")
	if !strings.Contains(out, `href="/" data-lang-aria-label="string_fhsy" aria-label="返回首页"`) {
		t.Fatalf("hub back link missing: %q", out)
	}
	if !strings.Contains(out, `<h1 class="member-mnav__title" data-lang="user_grzx">个人中心</h1>`) {
		t.Fatalf("hub title missing (hardcoded 个人中心 + data-lang): %q", out)
	}

	// hub section
	if !strings.Contains(out, `<section class="member-hub" aria-labelledby="member-hub-title">`) {
		t.Fatalf("hub section missing: %q", out)
	}
	if !strings.Contains(out, `<h2 id="member-hub-title" class="member-hub__name">测试用户</h2>`) {
		t.Fatalf("hub name missing: %q", out)
	}
	if !strings.Contains(out, `<p class="member-hub__group">普通会员</p>`) {
		t.Fatalf("hub group missing: %q", out)
	}

	// stats: 金币 + 未开通会员 (group id 1, no id > 2)
	if !strings.Contains(out, `<dt data-lang="user_jf">金币</dt>`) {
		t.Fatalf("金币 stat missing: %q", out)
	}
	if !strings.Contains(out, "<dd>1234</dd>") {
		t.Fatalf("金币 value missing: %q", out)
	}
	if !strings.Contains(out, `<dt data-lang="user_vip_state">会员状态</dt>`) {
		t.Fatalf("会员状态 stat missing: %q", out)
	}
	if !strings.Contains(out, `<dd data-lang="user_vip_not_open">未开通会员</dd>`) {
		t.Fatalf("未开通会员 stat missing: %q", out)
	}
	if strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("non-VIP must not render 到期时间")
	}

	// body / side / promo
	if !strings.Contains(out, `<div class="member-main">`) || !strings.Contains(out, `<div class="member-card">`) {
		t.Fatalf("member-main/member-card missing: %q", out)
	}
	if !strings.Contains(out, `<aside class="side member-side pb-member-shell__side">`) {
		t.Fatalf("member-side missing: %q", out)
	}
	if !strings.Contains(out, `href="/user/upgrade"`) {
		t.Fatalf("upgrade promo link missing: %q", out)
	}
	if !strings.Contains(out, `<strong class="member-side__promo-title" data-lang="member_vip_promo_title">升级为 VIP</strong>`) {
		t.Fatalf("upgrade promo title missing: %q", out)
	}
}

func TestRenderLoggedInVipExpiry(t *testing.T) {
	now := int64(2000000000) // fixed "now"
	end := now + 30*86400
	cfg := DefaultConfig()
	cfg.Now = now
	cfg.User = User{
		UserID:      42,
		UserName:    "VIP用户",
		Group:       Group{GroupName: "黄金会员", GroupID: "1,3,7"},
		UserPoints:  5000,
		UserEndTime: end,
	}
	out := render(t, cfg)

	if !strings.Contains(out, `<dt data-lang="user_dqsj">到期时间</dt>`) {
		t.Fatalf("VIP (group id > 2, future end) must render 到期时间: %q", out)
	}
	want := time.Unix(end, 0).UTC().Format("2006-01-02")
	if !strings.Contains(out, want) {
		t.Fatalf("到期时间 must render %q: %q", want, out)
	}
	if strings.Contains(out, `data-lang="user_vip_not_open"`) {
		t.Fatalf("active VIP must not render 未开通会员")
	}
}

func TestRenderLoggedInVipExpired(t *testing.T) {
	now := int64(2000000000)
	cfg := DefaultConfig()
	cfg.Now = now
	cfg.User = User{
		UserID:      42,
		UserName:    "过期VIP",
		Group:       Group{GroupName: "黄金会员", GroupID: "3"},
		UserEndTime: now - 86400, // already expired
	}
	out := render(t, cfg)

	if strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("expired VIP must not render 到期时间: %q", out)
	}
	if !strings.Contains(out, `<dd data-lang="user_vip_not_open">未开通会员</dd>`) {
		t.Fatalf("expired VIP must render 未开通会员: %q", out)
	}
}

func TestRenderNonVipGroupShowsNotOpen(t *testing.T) {
	// group id list "1,2": no id exceeds 2, so 未开通会员 even with a future end.
	cfg := DefaultConfig()
	cfg.Now = 2000000000
	cfg.User = User{
		UserID:      42,
		UserName:    "普通用户",
		Group:       Group{GroupName: "普通会员", GroupID: "1,2"},
		UserEndTime: 3000000000, // future, but group id <= 2
	}
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("group ids <= 2 must not render 到期时间: %q", out)
	}
	if !strings.Contains(out, `未开通会员`) {
		t.Fatalf("group ids <= 2 must render 未开通会员")
	}
}

func TestRenderLegacyGroupIDFallback(t *testing.T) {
	// user.group.group_id empty -> legacy user.group_id is consulted.
	cfg := DefaultConfig()
	cfg.Now = 2000000000
	cfg.User = User{
		UserID:      42,
		UserName:    "VIP",
		Group:       Group{GroupName: "黄金会员"},
		GroupID:     "7",
		UserEndTime: 3000000000,
	}
	out := render(t, cfg)
	if !strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("legacy user.group_id (7 > 2) must drive 到期时间: %q", out)
	}
}

// ---- sub-page (show_hub = false) ------------------------------------------

func TestRenderSubPageShowHubFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.ShowHub = boolPtr(false)
	cfg.Props.Active = strPtr("favs")
	out := render(t, cfg)

	// data-member-active follows props.active
	if !strings.Contains(out, `data-member-active="favs"`) {
		t.Fatalf("data-member-active must follow props.active: %q", out)
	}
	// non-hub back link points to mac_url('user/index')
	if !strings.Contains(out, `href="/user/index" data-lang-aria-label="member_shell_back_profile_aria" aria-label="返回个人中心"`) {
		t.Fatalf("non-hub back link missing: %q", out)
	}
	// the hub section and its fixed title are absent
	if strings.Contains(out, `<section class="member-hub"`) {
		t.Fatalf("show_hub=false must not render the member-hub section")
	}
	if strings.Contains(out, `data-lang="user_grzx">个人中心</h1>`) {
		t.Fatalf("show_hub=false must not render the hardcoded hub title")
	}
	// the resolved title (default 个人中心) renders without data-lang
	if !strings.Contains(out, `<h1 class="member-mnav__title">个人中心</h1>`) {
		t.Fatalf("non-hub title missing: %q", out)
	}
}

func TestRenderHubTitleIsFixedEvenWithCustomTitle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.Title = strPtr("自定义标题")
	out := render(t, cfg)
	// show_hub default true -> the hub branch hardcodes 个人中心, ignoring title
	if !strings.Contains(out, `data-lang="user_grzx">个人中心</h1>`) {
		t.Fatalf("hub branch must hardcode 个人中心: %q", out)
	}
	if strings.Contains(out, "自定义标题") {
		t.Fatalf("hub branch must ignore props.title: %q", out)
	}
}

// ---- title data-lang -------------------------------------------------------

func TestRenderTitleLangDataLang(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.ShowHub = boolPtr(false)
	cfg.Props.Title = strPtr("个人中心")
	cfg.Props.TitleLang = strPtr("user_grzx")
	out := render(t, cfg)
	if !strings.Contains(out, `<h1 class="member-mnav__title" data-lang="user_grzx">个人中心</h1>`) {
		t.Fatalf("matching title_lang must attach data-lang: %q", out)
	}
}

func TestRenderTitleLangMismatchDropsDataLang(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.ShowHub = boolPtr(false)
	cfg.Props.Title = strPtr("本周必看")
	cfg.Props.TitleLang = strPtr("user_grzx")
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="user_grzx"`) {
		t.Fatalf("mismatched title must not carry data-lang: %q", out)
	}
	if !strings.Contains(out, `<h1 class="member-mnav__title">本周必看</h1>`) {
		t.Fatalf("custom title must render without data-lang: %q", out)
	}
}

// ---- search toggle ---------------------------------------------------------

func TestRenderSearchAction(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.MnavAction = strPtr("search")
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-mnav__action member-mnav__action--search"`) {
		t.Fatalf("mnav_action=search must render the search toggle: %q", out)
	}
	if !strings.Contains(out, `aria-controls="plays-list-search"`) {
		t.Fatalf("search toggle missing aria-controls: %q", out)
	}
	if !strings.Contains(out, `ts-icon--icon-search`) {
		t.Fatalf("search toggle missing icon: %q", out)
	}
}

func TestRenderNoSearchActionByDefault(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	out := render(t, cfg)
	if strings.Contains(out, "member-mnav__action--search") {
		t.Fatalf("default render must not include the search toggle: %q", out)
	}
}

// ---- guest redirect --------------------------------------------------------

func TestRenderGuestRedirect(t *testing.T) {
	cfg := DefaultConfig() // zero user
	out := render(t, cfg)

	if !strings.Contains(out, `class="pb-member-shell member-shell pb-member-shell--guest"`) {
		t.Fatalf("guest render must carry the guest modifier: %q", out)
	}
	if !strings.Contains(out, `<div class="member-guest-redirect" aria-live="polite">`) {
		t.Fatalf("guest redirect missing: %q", out)
	}
	if !strings.Contains(out, `data-lang="member_guest_redirect_text">请先登录后查看会员中心</p>`) {
		t.Fatalf("guest redirect text missing: %q", out)
	}
	if !strings.Contains(out, `href="/user/login" data-lang="string_login">登录</a>`) {
		t.Fatalf("guest login link missing: %q", out)
	}
	// the logged-in sections are absent
	if strings.Contains(out, `<header class="member-mnav"`) {
		t.Fatalf("guest render must not include the member-mnav header")
	}
	if strings.Contains(out, `<section class="member-hub"`) {
		t.Fatalf("guest render must not include the member-hub section")
	}
}

func TestRenderRequireLoginFalseStillGates(t *testing.T) {
	// v11 quirk: p.require_login|default(true) turns false into true (Twig's
	// `default` filter treats false as empty), so the guest redirect still
	// renders. Reproduced faithfully and locked by this test.
	cfg := DefaultConfig()
	cfg.Props.RequireLogin = boolPtr(false)
	out := render(t, cfg)
	if !strings.Contains(out, "member-guest-redirect") {
		t.Fatalf("require_login=false must still render the guest redirect (v11 `|default(true)` quirk): %q", out)
	}
}

// ---- legacy aliases --------------------------------------------------------

func TestRenderLegacyTitleAndActive(t *testing.T) {
	cfg := Config{
		User:   loggedInUser(),
		Legacy: Legacy{Active: strPtr("favs"), Title: strPtr("我的收藏"), ShowHub: boolPtr(false)},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `data-member-active="favs"`) {
		t.Fatalf("legacy active must drive data-member-active: %q", out)
	}
	if !strings.Contains(out, `<h1 class="member-mnav__title">我的收藏</h1>`) {
		t.Fatalf("legacy title must drive the non-hub title: %q", out)
	}
}

// ---- body slots / member body ---------------------------------------------

func TestRenderSlotsBody(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Slots = []any{
		map[string]any{"component": "section", "id": "a"},
		map[string]any{"component": "section", "id": "b"},
	}
	var got []string
	cfg.Resolvers = &Resolvers{
		Block: func(block any, path string, preview bool) string {
			got = append(got, path)
			m, _ := block.(map[string]any)
			return "<div data-test-block>" + m["id"].(string) + "</div>"
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `<div data-test-block>a</div>`) || !strings.Contains(out, `<div data-test-block>b</div>`) {
		t.Fatalf("slots.body blocks must render: %q", out)
	}
	if len(got) != 2 || got[0] != "/body/0" || got[1] != "/body/1" {
		t.Fatalf("block paths = %v, want [/body/0 /body/1]", got)
	}
}

func TestRenderMemberBodyFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.MemberBody = template.HTML(`<section data-legacy-body>legacy</section>`)
	out := render(t, cfg)
	if !strings.Contains(out, `<section data-legacy-body>legacy</section>`) {
		t.Fatalf("member_body fallback must render raw: %q", out)
	}
}

func TestRenderEmptyBodyWhenNoSlotsOrMemberBody(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	out := render(t, cfg)
	// member-card renders empty (no slots, no member_body, no resolvers)
	idx := strings.Index(out, `<div class="member-card">`)
	if idx < 0 {
		t.Fatalf("member-card missing: %q", out)
	}
	rest := out[idx:]
	if strings.Contains(rest[:strings.Index(rest, "</div>")], "data-test") {
		t.Fatalf("empty body must render nothing")
	}
}

// ---- resolvers -------------------------------------------------------------

func TestRenderResolversInjectSubComponents(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Resolvers = &Resolvers{
		Avatar: func(uid int64, class string, size int) string {
			if uid != 42 || class != "member-hub__avatar" || size != 72 {
				t.Fatalf("avatar args = (%d,%q,%d), want (42,member-hub__avatar,72)", uid, class, size)
			}
			return `<img class="member-hub__avatar" data-avatar>`
		},
		HubMenu: func(active string) string {
			if active != "index" {
				t.Fatalf("hub menu active = %q, want index", active)
			}
			return `<nav class="member-hub-menu" data-hub>`
		},
		ProfileCard: func() string { return `<div data-profile-card>` },
		MemberNav: func(active string) string {
			if active != "index" {
				t.Fatalf("member nav active = %q, want index", active)
			}
			return `<a data-member-nav>`
		},
	}
	out := render(t, cfg)
	for _, want := range []string{
		`<img class="member-hub__avatar" data-avatar>`,
		`<nav class="member-hub-menu" data-hub>`,
		`<div data-profile-card>`,
		`<a data-member-nav>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("resolver output %q missing: %q", want, out)
		}
	}
}

func TestRenderURLResolverOverride(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Resolvers = &Resolvers{
		URL: func(action string) string { return "https://example.test/" + action },
	}
	out := render(t, cfg)
	if !strings.Contains(out, `href="https://example.test/user/upgrade"`) {
		t.Fatalf("URL resolver must drive the promo href: %q", out)
	}
}

// ---- escaping (negative cases) --------------------------------------------

func TestRenderEscapesTitle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.ShowHub = boolPtr(false)
	cfg.Props.Title = strPtr(`<script>alert(1)</script>`)
	out := render(t, cfg)
	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Fatalf("hostile title must be escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("hostile title must be HTML-escaped")
	}
}

func TestRenderEscapesUserNameAndGroup(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.User.UserName = `<img src=x onerror=alert(1)>`
	cfg.User.Group.GroupName = `"><script>alert(2)</script>`
	out := render(t, cfg)
	// the raw tags must never survive (the `<` of each is escaped), so no
	// actual <img>/<script> element can be injected.
	if strings.Contains(out, "<img src=x") || strings.Contains(out, "<script>alert(2)") {
		t.Fatalf("hostile user name/group must be escaped: %q", out)
	}
	if !strings.Contains(out, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Fatalf("hostile user name must be HTML-escaped: %q", out)
	}
	if !strings.Contains(out, "&lt;script&gt;alert(2)&lt;/script&gt;") {
		t.Fatalf("hostile group name must be HTML-escaped: %q", out)
	}
}

func TestRenderEscapesActiveAttribute(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Props.Active = strPtr(`x" onmouseover="alert(1)`)
	out := render(t, cfg)
	if strings.Contains(out, `onmouseover="`) {
		t.Fatalf("hostile active must be attribute-escaped: %q", out)
	}
}

// ---- validation & hygiene --------------------------------------------------

func TestValidateAlwaysNil(t *testing.T) {
	// member_shell props are string/boolean with no enum/min/max, so the typed
	// schema has nothing to drop; Validate is a uniform no-op.
	cases := []Props{
		{},
		DefaultProps(),
		{Title: strPtr("x"), ShowHub: boolPtr(false), RequireLogin: boolPtr(false), Active: strPtr("favs")},
	}
	for _, p := range cases {
		if err := p.Validate(); err != nil {
			t.Fatalf("Validate(%+v) = %v, want nil", p, err)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Now = 2000000000
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_i18n_key(", "user_avatar.twig", "member_hub_menu", "member_profile_card", "member_nav"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
