package memberhubmenu

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "member_hub_menu" {
		t.Fatalf("ID = %q, want member_hub_menu", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_member_hub_menu" {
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
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("schema prop count = %d, want 1", len(s))
	}
	active := s["active"]
	if active.Type != "string" || active.Trait != "member_active" {
		t.Fatalf("active schema = %+v, want string + member_active", active)
	}
	if active.Default != "" {
		t.Fatalf("active default = %v, want \"\"", active.Default)
	}
}

func TestItemsAreNineFixedEntries(t *testing.T) {
	items := Items()
	if len(items) != 9 {
		t.Fatalf("Items() count = %d, want 9", len(items))
	}
	want := []struct {
		key, url, icon, ico, label, lang string
	}{
		{"upgrade", "user/buy", "icon-wallet", "wallet", "充值中心", "user_recharge"},
		{"orders", "user/orders", "icon-receipt", "receipt", "充值记录", "user_recharge_record"},
		{"mall", "user/mall", "icon-bag", "bag", "金币商城", "mall_title"},
		{"checkin", "user/checkin", "icon-calendar", "calendar", "每日签到", "user_checkin_nav"},
		{"notify", "user/notify", "icon-bell", "bell", "消息中心", "notify_title"},
		{"favs", "user/favs", "icon-fav", "fav", "我的收藏", "user_my_collection"},
		{"plays", "user/plays", "icon-history", "history", "播放记录", "string_play_history"},
		{"info", "user/info", "icon-id-card", "profile", "资料修改", "user_zlxg"},
		{"invite", "user/invite", "icon-user-plus", "invite", "邀请好友", "string_user_invite"},
	}
	for i, w := range want {
		it := items[i]
		if it.Key != w.key || it.URLModel != w.url || it.IconName != w.icon || it.Ico != w.ico || it.Label != w.label || it.Lang != w.lang {
			t.Fatalf("Items()[%d] = %+v, want %+v", i, it, w)
		}
	}
}

// ---- render: positive ------------------------------------------------------

func TestRenderNineEntriesWithDefaultURLs(t *testing.T) {
	out := render(t, DefaultConfig())
	if n := strings.Count(out, "<li>"); n != 9 {
		t.Fatalf("<li> count = %d, want 9", n)
	}
	for _, href := range []string{
		"href=\"/user/buy\"",
		"href=\"/user/orders\"",
		"href=\"/user/mall\"",
		"href=\"/user/checkin\"",
		"href=\"/user/notify\"",
		"href=\"/user/favs\"",
		"href=\"/user/plays\"",
		"href=\"/user/info\"",
		"href=\"/user/invite\"",
	} {
		if !strings.Contains(out, href) {
			t.Fatalf("missing href %s in output", href)
		}
	}
	for _, label := range []string{"充值中心", "充值记录", "金币商城", "每日签到", "消息中心", "我的收藏", "播放记录", "资料修改", "邀请好友"} {
		if !strings.Contains(out, label) {
			t.Fatalf("missing label %q in output", label)
		}
	}
	if !strings.Contains(out, `data-lang-aria-label="member_hub_nav_aria"`) {
		t.Fatalf("missing data-lang-aria-label wrapper attribute")
	}
	if !strings.Contains(out, `aria-label="会员中心导航"`) {
		t.Fatalf("missing aria-label wrapper attribute")
	}
}

func TestRenderNoActiveNoHighlight(t *testing.T) {
	out := render(t, DefaultConfig())
	if strings.Contains(out, "is-on") {
		t.Fatalf("unexpected is-on highlight with no active")
	}
	if strings.Contains(out, `aria-current="page"`) {
		t.Fatalf("unexpected aria-current with no active")
	}
}

func TestRenderActiveMatchesEntry(t *testing.T) {
	cases := []struct {
		active string
		href   string
	}{
		{"upgrade", "/user/buy"},
		{"buy", "/user/buy"},
		{"pay", "/user/buy"},
		{"cards", "/user/buy"},
		{"benefits", "/user/buy"},
		{"orders", "/user/orders"},
		{"mall", "/user/mall"},
		{"checkin", "/user/checkin"},
		{"notify", "/user/notify"},
		{"favs", "/user/favs"},
		{"plays", "/user/plays"},
		{"info", "/user/info"},
		{"invite", "/user/invite"},
	}
	for _, c := range cases {
		out := render(t, Config{Props: Props{Active: c.active}})
		wantAnchor := `class="member-hub-menu__link is-on" href="` + c.href + `" aria-current="page"`
		if !strings.Contains(out, wantAnchor) {
			t.Fatalf("active %q: missing %q in output", c.active, wantAnchor)
		}
		if n := strings.Count(out, "is-on"); n != 1 {
			t.Fatalf("active %q: is-on count = %d, want exactly 1", c.active, n)
		}
		if n := strings.Count(out, `aria-current="page"`); n != 1 {
			t.Fatalf("active %q: aria-current count = %d, want exactly 1", c.active, n)
		}
	}
}

func TestRenderLegacyActiveFallback(t *testing.T) {
	out := render(t, Config{Props: Props{}, Legacy: Legacy{Active: "favs"}})
	if !strings.Contains(out, `class="member-hub-menu__link is-on" href="/user/favs" aria-current="page"`) {
		t.Fatalf("legacy active fallback did not light favs entry")
	}
}

func TestRenderPropsActiveTakesPrecedence(t *testing.T) {
	out := render(t, Config{Props: Props{Active: "info"}, Legacy: Legacy{Active: "favs"}})
	if !strings.Contains(out, `class="member-hub-menu__link is-on" href="/user/info" aria-current="page"`) {
		t.Fatalf("props.active should take precedence over legacy active")
	}
	if strings.Contains(out, `href="/user/favs" aria-current="page"`) {
		t.Fatalf("legacy active should not light favs when props.active is set")
	}
}

func TestRenderIconWrapperMarkup(t *testing.T) {
	out := render(t, DefaultConfig())
	// Leading icon: ico span wrapping the component_icon.twig inline wrapper.
	if !strings.Contains(out, `class="member-hub-menu__ico member-hub-menu__ico--wallet"`) {
		t.Fatalf("missing wallet ico span")
	}
	if !strings.Contains(out, `class="member-hub-menu__ico member-hub-menu__ico--profile"`) {
		t.Fatalf("missing profile ico span (info entry uses ico 'profile' not icon name)")
	}
	if !strings.Contains(out, `class="ts-icon ts-icon--inline ts-icon--icon-wallet member-hub-menu__svg" aria-hidden="true"`) {
		t.Fatalf("missing wallet icon inline wrapper")
	}
	// Trailing arrow: chevron-right inline wrapper, one per entry.
	if n := strings.Count(out, `class="ts-icon ts-icon--inline ts-icon--chevron-right member-hub-menu__arrow" aria-hidden="true"`); n != 9 {
		t.Fatalf("chevron-right arrow count = %d, want 9", n)
	}
}

func TestRenderIconSVGBodiesPresent(t *testing.T) {
	out := render(t, DefaultConfig())
	for name, marker := range map[string]string{
		"icon-wallet":    "M19 7V4a1 1 0 0 0-1-1H5",
		"icon-receipt":   "M4 2v20l2-1",
		"icon-bag":       "M6 2 3 6v14",
		"icon-calendar":  "M8 2v4",
		"icon-bell":      "M6 8a6 6 0 0 1 12 0",
		"icon-fav":       "M19 21l-7-5-7 5V5",
		"icon-history":   "M3 12a9 9 0 1 0 9-9",
		"icon-id-card":   "M6.17 15a3 3 0 0 1 5.66 0",
		"icon-user-plus": "M16 21v-2a4 4 0 0 0-4-4H6",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("missing inline SVG body for %s (marker %q)", name, marker)
		}
	}
	if !strings.Contains(out, "M9 18l6-6-6-6") {
		t.Fatalf("missing chevron-right inline SVG body")
	}
}

func TestRenderCustomURLResolver(t *testing.T) {
	out := render(t, Config{
		Props: Props{Active: "mall"},
		Resolvers: &Resolvers{URL: func(model string) string {
			return "https://cdn.example/x/" + model
		}},
	})
	if !strings.Contains(out, `href="https://cdn.example/x/user/mall"`) {
		t.Fatalf("custom URL resolver not honored")
	}
	// The on flag is independent of the URL resolution.
	if !strings.Contains(out, `class="member-hub-menu__link is-on" href="https://cdn.example/x/user/mall" aria-current="page"`) {
		t.Fatalf("custom URL resolver should still carry is-on/aria-current")
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{Props: Props{Active: "checkin"}}
	a := render(t, cfg)
	b := render(t, cfg)
	if a != b {
		t.Fatalf("Render is not deterministic across equal-input calls")
	}
}

// ---- render: negative ------------------------------------------------------

func TestRenderSubstringDoesNotMatch(t *testing.T) {
	// Twig `active in it.match` is exact equality: a prefix/substring of a slug
	// must not light any entry.
	for _, active := range []string{"ord", "upgrad", "wallet", "profil", "order", "buyer"} {
		out := render(t, Config{Props: Props{Active: active}})
		if strings.Contains(out, "is-on") {
			t.Fatalf("active %q should not match any entry but lit one", active)
		}
		if strings.Contains(out, `aria-current="page"`) {
			t.Fatalf("active %q should not produce aria-current", active)
		}
	}
}

func TestRenderEmptyActiveDoesNotMatch(t *testing.T) {
	out := render(t, Config{Props: Props{Active: ""}, Legacy: Legacy{Active: ""}})
	if strings.Contains(out, "is-on") || strings.Contains(out, `aria-current="page"`) {
		t.Fatalf("empty active should light nothing")
	}
}

func TestRenderActiveIsNeverEmitted(t *testing.T) {
	// The active prop is only used for the match comparison; it is never
	// rendered into the output, so a hostile value cannot inject markup.
	hostile := `"><script>alert(1)</script>`
	out := render(t, Config{Props: Props{Active: hostile}})
	if strings.Contains(out, "<script>") {
		t.Fatalf("active value leaked into output as markup")
	}
	if strings.Contains(out, hostile) {
		t.Fatalf("active value leaked into output verbatim")
	}
	if strings.Contains(out, "is-on") {
		t.Fatalf("hostile active must not light any entry")
	}
}

func TestRenderUnknownIconEmitsEmptyBody(t *testing.T) {
	// An unknown icon name resolves to an empty body (the v11 shared wrapper
	// would render nothing for a missing fragment); this must not panic and
	// must not inject anything.
	if got := iconSVGBy["does-not-exist"]; got != "" {
		t.Fatalf("unknown icon body = %q, want empty", got)
	}
}
