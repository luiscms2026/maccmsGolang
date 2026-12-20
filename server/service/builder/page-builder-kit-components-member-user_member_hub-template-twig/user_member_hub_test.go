package usermemberhub

import (
	"bytes"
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
	if m.ID != "user_member_hub" {
		t.Fatalf("ID = %q, want user_member_hub", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_member_hub" {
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
	// component.json "props" is an empty object — user_member_hub has no
	// designer-configurable props.
	if got := Schema(); len(got) != 0 {
		t.Fatalf("schema prop count = %d, want 0", len(got))
	}
}

func TestQuickItemsAndTilesAreFixed(t *testing.T) {
	quick := QuickItems()
	if len(quick) != 4 {
		t.Fatalf("QuickItems() count = %d, want 4", len(quick))
	}
	wantQuick := []Entry{
		{"user/plays", "icon-history", "播放记录", "string_play_history"},
		{"user/favs", "icon-fav", "我的收藏", "user_my_collection"},
		{"user/notify", "bell", "消息中心", "notify_title"},
		{"user/buy", "vip", "充值中心", "user_recharge"},
	}
	for i, w := range wantQuick {
		if quick[i] != w {
			t.Fatalf("QuickItems()[%d] = %+v, want %+v", i, quick[i], w)
		}
	}

	tiles := TileItems()
	if len(tiles) != 7 {
		t.Fatalf("TileItems() count = %d, want 7", len(tiles))
	}
	wantTiles := []Entry{
		{"user/benefits", "benefits", "我的权益", "user_my_benefits"},
		{"user/orders", "icon-receipt", "充值记录", "user_recharge_record"},
		{"user/mall", "coins", "金币商城", "mall_title"},
		{"user/checkin", "checkin", "每日签到", "user_checkin_nav"},
		{"user/info", "profile", "资料修改", "user_zlxg"},
		{"user/plog", "points", "金币记录", "user_jfjl"},
		{"user/invite", "invite", "邀请好友", "string_user_invite"},
	}
	for i, w := range wantTiles {
		if tiles[i] != w {
			t.Fatalf("TileItems()[%d] = %+v, want %+v", i, tiles[i], w)
		}
	}
}

// ---- render: guest ---------------------------------------------------------

func TestRenderGuestRedirect(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `class="pb-member-hub pb-member-hub--guest" data-component="user_member_hub"`) {
		t.Fatalf("guest root missing: %q", out)
	}
	if !strings.Contains(out, `<p class="pb-member-hub__guest" data-lang="member_guest_redirect_text">请先登录后查看会员中心</p>`) {
		t.Fatalf("guest text missing: %q", out)
	}
	if !strings.Contains(out, `href="/user/login" data-lang="string_login">登录</a>`) {
		t.Fatalf("guest login link missing: %q", out)
	}
	// logged-in sections are absent
	if strings.Contains(out, "pb-member-hub__hero") {
		t.Fatalf("guest render must not include the hero section")
	}
	if strings.Contains(out, "pb-member-hub__quick") {
		t.Fatalf("guest render must not include the quick nav")
	}
	if strings.Contains(out, "pb-member-hub__menu") {
		t.Fatalf("guest render must not include the tiles menu")
	}
}

// ---- render: logged-in hero ------------------------------------------------

func TestRenderLoggedInHubDefault(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	out := render(t, cfg)

	if !strings.Contains(out, `class="pb-member-hub" data-component="user_member_hub"`) {
		t.Fatalf("logged-in root missing: %q", out)
	}
	if strings.Contains(out, "pb-member-hub--guest") {
		t.Fatalf("logged-in render must not carry the guest modifier")
	}

	// profile link
	if !strings.Contains(out, `href="/user/info" data-lang-aria-label="string_actor_grzl" aria-label="个人资料"`) {
		t.Fatalf("profile link missing: %q", out)
	}
	if !strings.Contains(out, `<strong class="pb-member-hub__name">测试用户</strong>`) {
		t.Fatalf("hub name missing: %q", out)
	}
	// group badge (group_name non-empty)
	if !strings.Contains(out, `<span class="pb-member-hub__group-text">普通会员</span>`) {
		t.Fatalf("group badge text missing: %q", out)
	}
	if !strings.Contains(out, `class="ts-icon ts-icon--inline ts-icon--vip pb-member-hub__group-svg"`) {
		t.Fatalf("group badge vip icon missing: %q", out)
	}

	// vip upgrade bar
	if !strings.Contains(out, `class="pb-member-hub__vip" href="/user/buy"`) {
		t.Fatalf("vip bar link missing: %q", out)
	}
	if !strings.Contains(out, `data-lang="play_mssj">马上升级`) {
		t.Fatalf("vip bar title missing: %q", out)
	}

	// stats: 金币 + 用户组 + 会员状态 (group id 1 => 未开通会员)
	if n := strings.Count(out, `role="listitem"`); n != 3 {
		t.Fatalf("stat listitem count = %d, want 3", n)
	}
	if !strings.Contains(out, `<span class="pb-member-hub__stat-val">1234</span>`) {
		t.Fatalf("金币 stat value missing: %q", out)
	}
	if !strings.Contains(out, `data-lang="user_jf">金币`) {
		t.Fatalf("金币 stat label missing: %q", out)
	}
	if !strings.Contains(out, `data-lang="string_group">用户组`) {
		t.Fatalf("用户组 stat label missing: %q", out)
	}
	if !strings.Contains(out, `data-lang="user_vip_not_open">未开通会员`) {
		t.Fatalf("未开通会员 stat missing: %q", out)
	}
	if strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("non-VIP must not render 到期时间")
	}

	// quick nav: 4 entries
	if !strings.Contains(out, `data-lang-aria-label="member_hub_quick_entry_aria" aria-label="快捷入口"`) {
		t.Fatalf("quick nav wrapper missing: %q", out)
	}
	if n := strings.Count(out, `class="pb-member-hub__quick-item"`); n != 4 {
		t.Fatalf("quick item count = %d, want 4", n)
	}
	for _, href := range []string{"/user/plays", "/user/favs", "/user/notify", "/user/buy"} {
		if !strings.Contains(out, `href="`+href+`"`) {
			t.Fatalf("missing quick href %s", href)
		}
	}

	// tiles: 7 entries
	if !strings.Contains(out, `aria-labelledby="pb-member-hub-services"`) {
		t.Fatalf("tiles section aria-labelledby missing: %q", out)
	}
	if !strings.Contains(out, `<h2 class="pb-member-hub__heading" id="pb-member-hub-services" data-lang="string_member_hub_more_services">更多服务</h2>`) {
		t.Fatalf("tiles heading missing: %q", out)
	}
	if !strings.Contains(out, `data-lang-aria-label="string_member_hub_more_services" aria-label="更多服务"`) {
		t.Fatalf("tiles nav wrapper missing: %q", out)
	}
	if n := strings.Count(out, `class="pb-member-hub__menu-item"`); n != 7 {
		t.Fatalf("tile item count = %d, want 7", n)
	}
	for _, href := range []string{"/user/benefits", "/user/orders", "/user/mall", "/user/checkin", "/user/info", "/user/plog", "/user/invite"} {
		if !strings.Contains(out, `href="`+href+`"`) {
			t.Fatalf("missing tile href %s", href)
		}
	}
	// trailing chevron arrow, one per tile
	if n := strings.Count(out, `ts-icon--chevron-right pb-member-hub__menu-arrow-ico`); n != 7 {
		t.Fatalf("tile arrow count = %d, want 7", n)
	}
}

// ---- display name default chain -------------------------------------------

func TestRenderNickNamePreferredAndTrimmed(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.User.UserNickName = "  昵称 A  "
	cfg.User.UserName = "用户名 B"
	out := render(t, cfg)
	if !strings.Contains(out, `<strong class="pb-member-hub__name">昵称 A</strong>`) {
		t.Fatalf("trimmed nick name must win: %q", out)
	}
	if strings.Contains(out, "用户名 B") {
		t.Fatalf("user_name must not leak when nick name is set")
	}
}

func TestRenderUserNameFallbackWhenNickEmpty(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.User.UserNickName = "   " // trims to empty
	cfg.User.UserName = "用户名 B"
	out := render(t, cfg)
	if !strings.Contains(out, `<strong class="pb-member-hub__name">用户名 B</strong>`) {
		t.Fatalf("user_name must be the fallback: %q", out)
	}
}

// ---- group display ---------------------------------------------------------

func TestRenderGroupBadgeHiddenWhenEmpty(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.User.Group = Group{GroupName: "", GroupID: "1"}
	out := render(t, cfg)
	if strings.Contains(out, "pb-member-hub__group-text") {
		t.Fatalf("empty group name must not render the hero badge")
	}
	// but the 用户组 stat still renders the em dash fallback
	if !strings.Contains(out, `data-lang="string_group">用户组`) {
		t.Fatalf("用户组 stat must still render")
	}
	if !strings.Contains(out, `pb-member-hub__stat-val--text">—</span>`) {
		t.Fatalf("用户组 stat must fall back to em dash '—': %q", out)
	}
}

// ---- expiry stat -----------------------------------------------------------

func TestRenderVipExpiry(t *testing.T) {
	now := int64(2000000000)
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
	if !strings.Contains(out, `data-lang="user_dqsj">到期时间`) {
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

func TestRenderVipExpiredShowsNotOpen(t *testing.T) {
	now := int64(2000000000)
	cfg := DefaultConfig()
	cfg.Now = now
	cfg.User = User{
		UserID:      42,
		UserName:    "过期VIP",
		Group:       Group{GroupName: "黄金会员", GroupID: "3"},
		UserEndTime: now - 86400,
	}
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="user_dqsj"`) {
		t.Fatalf("expired VIP must not render 到期时间: %q", out)
	}
	if !strings.Contains(out, `data-lang="user_vip_not_open">未开通会员`) {
		t.Fatalf("expired VIP must render 未开通会员")
	}
}

func TestRenderNonVipGroupShowsNotOpen(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Now = 2000000000
	cfg.User = User{
		UserID:      42,
		UserName:    "普通用户",
		Group:       Group{GroupName: "普通会员", GroupID: "1,2"},
		UserEndTime: 3000000000, // future, but no group id > 2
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

// ---- resolvers -------------------------------------------------------------

func TestRenderURLResolverOverride(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.Resolvers = &Resolvers{URL: func(action string) string {
		return "https://example.test/" + action
	}}
	out := render(t, cfg)
	for _, href := range []string{
		"https://example.test/user/info",
		"https://example.test/user/buy",
		"https://example.test/user/plays",
		"https://example.test/user/benefits",
	} {
		if !strings.Contains(out, `href="`+href+`"`) {
			t.Fatalf("missing resolved href %s", href)
		}
	}
}

func TestRenderAvatarResolver(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.User.UserNickName = "昵称 A"
	cfg.Resolvers = &Resolvers{
		Avatar: func(uid int64, class string, size int, alt string) string {
			if uid != 42 || class != "pb-member-hub__avatar" || size != 72 || alt != "昵称 A" {
				t.Fatalf("avatar args = (%d,%q,%d,%q), want (42,pb-member-hub__avatar,72,昵称 A)", uid, class, size, alt)
			}
			return `<img class="pb-member-hub__avatar" data-avatar>`
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="pb-member-hub__avatar" data-avatar>`) {
		t.Fatalf("avatar resolver output missing: %q", out)
	}
}

func TestRenderDateFmtResolver(t *testing.T) {
	now := int64(2000000000)
	cfg := DefaultConfig()
	cfg.Now = now
	cfg.User = User{
		UserID:      42,
		UserName:    "VIP",
		Group:       Group{GroupName: "黄金会员", GroupID: "3"},
		UserEndTime: now + 86400,
	}
	cfg.Resolvers = &Resolvers{DateFmt: func(unix int64) string { return "custom-" + time.Unix(unix, 0).UTC().Format("2006-01-02") }}
	out := render(t, cfg)
	if !strings.Contains(out, "custom-") {
		t.Fatalf("DateFmt resolver not honored: %q", out)
	}
}

// ---- icons -----------------------------------------------------------------

func TestRenderIconSVGBodiesPresent(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	out := render(t, cfg)
	for name, marker := range map[string]string{
		"vip":           "m24 5 5.6 11.4L42 18.2",
		"coins":         "M36.18 20.74A12 12 0 1 1 20.68 36",
		"checkin":       "M15 6v8M33 6v8M8 19h32M17 29l4 4 10-10",
		"bell":          "M12 32h24l-2.5-4V20a9.5 9.5 0 0 0-19 0v8L12 32Z",
		"benefits":      "M13 7.5h22a3 3 0 0 1 3 3v30L24 33",
		"profile":       "M24 6 28.5 10l6.2-.2",
		"points":        "M10 13h20a4 4 0 0 1 4 4v21H14",
		"invite":        "M10 12h28a4 4 0 0 1 4 4v17",
		"chevron-right": "M9 18l6-6-6-6",
		"icon-history":  "M3 12a9 9 0 1 0 9-9",
		"icon-fav":      "M19 21l-7-5-7 5V5",
		"icon-receipt":  "M4 2v20l2-1 2 1",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("missing inline SVG body for %s (marker %q)", name, marker)
		}
	}
}

func TestRenderUnknownIconEmitsEmptyBody(t *testing.T) {
	if got := iconSVGBy["does-not-exist"]; got != "" {
		t.Fatalf("unknown icon body = %q, want empty", got)
	}
}

// ---- escaping (negative cases) --------------------------------------------

func TestRenderEscapesUserNameAndGroup(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	cfg.User.UserName = `<img src=x onerror=alert(1)>`
	cfg.User.Group.GroupName = `"><script>alert(2)</script>`
	out := render(t, cfg)
	if strings.Contains(out, "<img src=x") || strings.Contains(out, "<script>alert(2)") {
		t.Fatalf("hostile user name/group must be escaped: %q", out)
	}
	if !strings.Contains(out, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Fatalf("hostile user name must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;alert(2)&lt;/script&gt;") {
		t.Fatalf("hostile group name must be HTML-escaped")
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User = loggedInUser()
	out := render(t, cfg)
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "component_icon.twig", "user_avatar.twig"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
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

// ---- helper coercion (unit) ------------------------------------------------

func TestLeadingIntCoercion(t *testing.T) {
	cases := map[string]int{
		"3":    3,
		"3abc": 3,
		"":     0,
		"abc":  0,
		" 7 ":  7,
		"12":   12,
	}
	for in, want := range cases {
		if got := leadingInt(in); got != want {
			t.Fatalf("leadingInt(%q) = %d, want %d", in, got, want)
		}
	}
}
