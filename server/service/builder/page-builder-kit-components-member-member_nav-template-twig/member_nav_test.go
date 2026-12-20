package membernav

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
	if m.ID != "member_nav" {
		t.Fatalf("ID = %q, want member_nav", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_member_nav" {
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
	if active.Default != "index" {
		t.Fatalf("active default = %v, want \"index\"", active.Default)
	}
}

func TestItemsAreEightFixedEntries(t *testing.T) {
	items := Items()
	if len(items) != 8 {
		t.Fatalf("Items() count = %d, want 8", len(items))
	}
	want := []struct {
		key, url, icon, ico, label, lang string
		vip                              bool
	}{
		{"index", "user/index", "icon-home", "home", "会员中心", "string_mac_hyzx", false},
		{"info", "user/info", "icon-id-card", "profile", "资料修改", "user_zlxg", false},
		{"notify", "user/notify", "icon-bell", "bell", "消息中心", "notify_title", false},
		{"dynamics", "user/dynamics", "icon-users", "users", "我的圈子", "social_circle", false},
		{"favs", "user/favs", "icon-fav", "fav", "我的收藏", "user_my_collection", false},
		{"plays", "user/plays", "icon-history", "history", "播放记录", "string_play_history", false},
		{"buy", "user/buy", "icon-wallet", "wallet", "充值中心", "user_recharge", true},
		{"orders", "user/orders", "icon-receipt", "receipt", "充值记录", "user_recharge_record", false},
	}
	for i, w := range want {
		it := items[i]
		if it.Key != w.key || it.URLModel != w.url || it.IconName != w.icon || it.Ico != w.ico || it.Label != w.label || it.Lang != w.lang || it.VIP != w.vip {
			t.Fatalf("Items()[%d] = %+v, want %+v", i, it, w)
		}
	}
	// The plays entry lights for plays AND downs.
	if len(items[5].Match) != 2 || items[5].Match[0] != "plays" || items[5].Match[1] != "downs" {
		t.Fatalf("plays entry Match = %v, want [plays downs]", items[5].Match)
	}
	// The buy entry lights for the five recharge-family slugs.
	if len(items[6].Match) != 5 {
		t.Fatalf("buy entry Match = %v, want 5 slugs", items[6].Match)
	}
}

// ---- render: positive ------------------------------------------------------

func TestRenderEightEntriesWithDefaultURLs(t *testing.T) {
	out := render(t, DefaultConfig())
	if n := strings.Count(out, "<li>"); n != 8 {
		t.Fatalf("<li> count = %d, want 8", n)
	}
	for _, href := range []string{
		"href=\"/user/index\"",
		"href=\"/user/info\"",
		"href=\"/user/notify\"",
		"href=\"/user/dynamics\"",
		"href=\"/user/favs\"",
		"href=\"/user/plays\"",
		"href=\"/user/buy\"",
		"href=\"/user/orders\"",
	} {
		if !strings.Contains(out, href) {
			t.Fatalf("missing href %s in output", href)
		}
	}
	for _, label := range []string{"会员中心", "资料修改", "消息中心", "我的圈子", "我的收藏", "播放记录", "充值中心", "充值记录"} {
		if !strings.Contains(out, label) {
			t.Fatalf("missing label %q in output", label)
		}
	}
	if !strings.Contains(out, `class="member-nav__list" data-component="member_nav"`) {
		t.Fatalf("missing the member-nav__list root with data-component")
	}
}

func TestRenderDefaultActiveLightsIndex(t *testing.T) {
	// component.json active default is "index", so with empty props the 会员中心
	// entry is highlighted (and is the only highlighted entry).
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `href="/user/index" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatalf("default render must light the index entry")
	}
	if n := strings.Count(out, "is-on"); n != 1 {
		t.Fatalf("default is-on count = %d, want exactly 1", n)
	}
	if n := strings.Count(out, `aria-current="page"`); n != 1 {
		t.Fatalf("default aria-current count = %d, want exactly 1", n)
	}
}

func TestRenderActiveMatchesEntry(t *testing.T) {
	cases := []struct {
		active string
		href   string
	}{
		{"index", "/user/index"},
		{"info", "/user/info"},
		{"notify", "/user/notify"},
		{"dynamics", "/user/dynamics"},
		{"favs", "/user/favs"},
		{"plays", "/user/plays"},
		{"orders", "/user/orders"},
		// recharge-family slugs all light the 充值中心 entry
		{"upgrade", "/user/buy"},
		{"buy", "/user/buy"},
		{"pay", "/user/buy"},
		{"cards", "/user/buy"},
		{"benefits", "/user/buy"},
	}
	for _, c := range cases {
		out := render(t, Config{Props: Props{Active: c.active}})
		wantAnchor := `href="` + c.href + `" class="member-nav__link is-on" aria-current="page"`
		if c.href == "/user/buy" {
			// 充值中心 always carries the --vip modifier before is-on.
			wantAnchor = `href="/user/buy" class="member-nav__link member-nav__link--vip is-on" aria-current="page"`
			// cards/benefits light without aria-current (see subset test)
			if c.active == "cards" || c.active == "benefits" {
				wantAnchor = `href="/user/buy" class="member-nav__link member-nav__link--vip is-on"`
			}
		}
		if !strings.Contains(out, wantAnchor) {
			t.Fatalf("active %q: missing %q in output", c.active, wantAnchor)
		}
		if n := strings.Count(out, "is-on"); n != 1 {
			t.Fatalf("active %q: is-on count = %d, want exactly 1", c.active, n)
		}
	}
}

func TestRenderPlaysDownsSubset(t *testing.T) {
	// downs lights 播放记录 but does NOT set aria-current (v11:
	// `active == 'plays' or active == 'downs'` for is-on, `active == 'plays'`
	// for aria-current).
	out := render(t, Config{Props: Props{Active: "downs"}})
	if !strings.Contains(out, `href="/user/plays" class="member-nav__link is-on"`) {
		t.Fatalf("active downs must light the plays entry")
	}
	if strings.Contains(out, `href="/user/plays" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatalf("active downs must NOT set aria-current on the plays entry")
	}
	if n := strings.Count(out, `aria-current="page"`); n != 0 {
		t.Fatalf("active downs aria-current count = %d, want 0", n)
	}
}

func TestRenderBuyCardsBenefitsSubset(t *testing.T) {
	// cards/benefits light 充值中心 but do NOT set aria-current (v11 aria-current
	// subset is {upgrade, buy, pay}).
	for _, active := range []string{"cards", "benefits"} {
		out := render(t, Config{Props: Props{Active: active}})
		if !strings.Contains(out, `href="/user/buy" class="member-nav__link member-nav__link--vip is-on"`) {
			t.Fatalf("active %q must light the buy entry", active)
		}
		if strings.Contains(out, `href="/user/buy" class="member-nav__link member-nav__link--vip is-on" aria-current="page"`) {
			t.Fatalf("active %q must NOT set aria-current on the buy entry", active)
		}
		if n := strings.Count(out, `aria-current="page"`); n != 0 {
			t.Fatalf("active %q aria-current count = %d, want 0", active, n)
		}
	}
}

func TestRenderVIPModifierAlwaysOnBuyEntry(t *testing.T) {
	// The 充值中心 link carries member-nav__link--vip even when it is not active.
	out := render(t, Config{Props: Props{Active: "index"}})
	if !strings.Contains(out, `href="/user/buy" class="member-nav__link member-nav__link--vip"`) {
		t.Fatalf("buy entry must always carry the --vip modifier")
	}
}

func TestRenderLegacyActiveFallback(t *testing.T) {
	out := render(t, Config{Props: Props{}, Legacy: Legacy{Active: "favs"}})
	if !strings.Contains(out, `href="/user/favs" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatalf("legacy active fallback did not light favs entry")
	}
}

func TestRenderPropsActiveTakesPrecedence(t *testing.T) {
	out := render(t, Config{Props: Props{Active: "info"}, Legacy: Legacy{Active: "favs"}})
	if !strings.Contains(out, `href="/user/info" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatalf("props.active should take precedence over legacy active")
	}
	if strings.Contains(out, `href="/user/favs" aria-current="page"`) {
		t.Fatalf("legacy active should not light favs when props.active is set")
	}
}

func TestRenderIconWrapperMarkup(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `class="member-nav__ico member-nav__ico--home" aria-hidden="true"`) {
		t.Fatalf("missing home ico span (outer aria-hidden)")
	}
	if !strings.Contains(out, `class="member-nav__ico member-nav__ico--profile" aria-hidden="true"`) {
		t.Fatalf("missing profile ico span (info entry uses ico 'profile')")
	}
	if !strings.Contains(out, `class="ts-icon ts-icon--inline ts-icon--icon-home member-nav__svg" aria-hidden="true"`) {
		t.Fatalf("missing icon-home inline wrapper")
	}
	if !strings.Contains(out, `class="ts-icon ts-icon--inline ts-icon--icon-id-card member-nav__svg" aria-hidden="true"`) {
		t.Fatalf("missing icon-id-card inline wrapper (info entry icon name)")
	}
}

func TestRenderIconSVGBodiesPresent(t *testing.T) {
	out := render(t, DefaultConfig())
	for name, marker := range map[string]string{
		"icon-home":    "M15 21v-8a1 1 0 0 0-1-1h-4",
		"icon-id-card": "M6.17 15a3 3 0 0 1 5.66 0",
		"icon-bell":    "M6 8a6 6 0 0 1 12 0",
		"icon-users":   "M16 21v-2a4 4 0 0 0-4-4H6",
		"icon-fav":     "M19 21l-7-5-7 5V5",
		"icon-history": "M3 12a9 9 0 1 0 9-9",
		"icon-wallet":  "M19 7V4a1 1 0 0 0-1-1H5",
		"icon-receipt": "M4 2v20l2-1",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("missing inline SVG body for %s (marker %q)", name, marker)
		}
	}
	if n := strings.Count(out, "<svg "); n != 8 {
		t.Fatalf("<svg> count = %d, want 8", n)
	}
}

func TestRenderCustomURLResolver(t *testing.T) {
	out := render(t, Config{
		Props: Props{Active: "mall"},
		Resolvers: &Resolvers{URL: func(model string) string {
			return "https://cdn.example/x/" + model
		}},
	})
	// "mall" does not light any member_nav entry (it is a member_hub_menu slug).
	if strings.Contains(out, "is-on") {
		t.Fatalf("active mall must not light any member_nav entry")
	}
	if !strings.Contains(out, `href="https://cdn.example/x/user/index"`) {
		t.Fatalf("custom URL resolver not honored")
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{Props: Props{Active: "notify"}}
	a := render(t, cfg)
	b := render(t, cfg)
	if a != b {
		t.Fatalf("Render is not deterministic across equal-input calls")
	}
}

// ---- render: negative ------------------------------------------------------

func TestRenderSubstringDoesNotMatch(t *testing.T) {
	// Twig `active == 'x'` / `active in [...]` is exact equality: a prefix or
	// substring of a slug must not light any entry.
	for _, active := range []string{"ind", "inf", "notif", "dynam", "play", "order", "upgrad", "benefit"} {
		out := render(t, Config{Props: Props{Active: active}})
		if strings.Contains(out, "is-on") {
			t.Fatalf("active %q should not match any entry but lit one", active)
		}
		if strings.Contains(out, `aria-current="page"`) {
			t.Fatalf("active %q should not produce aria-current", active)
		}
	}
}

func TestRenderUnknownActiveLightsNothing(t *testing.T) {
	out := render(t, Config{Props: Props{Active: "does-not-exist"}, Legacy: Legacy{Active: ""}})
	if strings.Contains(out, "is-on") || strings.Contains(out, `aria-current="page"`) {
		t.Fatalf("unknown active should light nothing")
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

func TestRenderEscapesLabel(t *testing.T) {
	// Labels are compile-time constants (not user input), but the URL resolver
	// is a dynamic value: a crafted URL must be escaped, never emitted raw.
	out := render(t, Config{
		Props:     Props{Active: "index"},
		Resolvers: &Resolvers{URL: func(string) string { return `/user/index?a=1&b=2` }},
	})
	if !strings.Contains(out, "&amp;") {
		t.Fatalf("expected HTML-escaped ampersand in resolved URL")
	}
	if strings.Contains(out, "?a=1&b=") {
		t.Fatalf("raw '&' must not survive escaping")
	}
}

func TestRenderRejectsDangerousURLScheme(t *testing.T) {
	out := render(t, Config{
		Props:     Props{Active: "index"},
		Resolvers: &Resolvers{URL: func(string) string { return "javascript:alert(1)" }},
	})
	if strings.Contains(out, "javascript:") {
		t.Fatalf("javascript: URL must be filtered")
	}
	if !strings.Contains(out, "ZgotmplZ") {
		t.Fatalf("expected the html/template filtered-URL sentinel")
	}
}

func TestRenderNoInjectedTag(t *testing.T) {
	out := render(t, Config{
		Props:     Props{Active: "index"},
		Resolvers: &Resolvers{URL: func(string) string { return `"</a><script>alert(1)</script>` }},
	})
	if strings.Contains(out, "<script>") {
		t.Fatalf("injected <script> must not be emitted")
	}
}

func TestRenderNoTwigArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "maccms."} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("output must not contain %q: %s", forbidden, out)
		}
	}
}

func TestRenderUnknownIconEmitsEmptyBody(t *testing.T) {
	// An unknown icon name resolves to an empty body (the v11 shared wrapper
	// would render nothing for a missing fragment); this must not panic.
	if got := iconSVGBy["does-not-exist"]; got != "" {
		t.Fatalf("unknown icon body = %q, want empty", got)
	}
}
