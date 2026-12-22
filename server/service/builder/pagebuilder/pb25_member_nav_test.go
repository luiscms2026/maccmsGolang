package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB25 is the PB25 entry: it locks the member_nav component wiring — the
// page-tree -> typed-props -> HTML chain through the membernav component — under
// stable sub-test names so `go test -run '^TestPB25$'` selects every case
// instead of matching zero tests.
func TestPB25(t *testing.T) {
	t.Run("props_defaults_active_index", testMemberNavDefaults)
	t.Run("props_active_custom", testMemberNavActive)
	t.Run("legacy_active_fallback", testMemberNavLegacy)
	t.Run("vip_modifier_and_aria_current", testMemberNavVip)
	t.Run("routes_resolved", testMemberNavRoutes)
	t.Run("sanitizer_preserves", testMemberNavSanitizerPreserves)
}

func renderMemberNavBlock(t *testing.T, block map[string]any, rt MemberNavRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMemberNav(&buf, block, rt); err != nil {
		t.Fatalf("RenderMemberNav: %v", err)
	}
	return buf.String()
}

func testMemberNavDefaults(t *testing.T) {
	out := renderMemberNavBlock(t, map[string]any{"component": "member_nav"}, MemberNavRuntime{})
	if !strings.Contains(out, `<ul class="member-nav__list" data-component="member_nav">`) {
		t.Fatalf("defaults: missing wrapper: %s", out)
	}
	// active defaults to index -> 会员中心 highlighted.
	if !strings.Contains(out, `href="/user/index" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatal("defaults: 会员中心 must be highlighted with aria-current")
	}
	// eight entries.
	if got := strings.Count(out, `class="member-nav__link`); got != 8 {
		t.Fatalf("defaults: expected 8 nav links, got %d", got)
	}
}

func testMemberNavActive(t *testing.T) {
	block := map[string]any{"component": "member_nav", "props": map[string]any{"active": "notify"}}
	out := renderMemberNavBlock(t, block, MemberNavRuntime{})
	if !strings.Contains(out, `href="/user/notify" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatal("active=notify must highlight 消息中心")
	}
	if strings.Contains(out, `href="/user/index" class="member-nav__link is-on"`) {
		t.Fatal("active=notify must not highlight 会员中心")
	}
}

func testMemberNavLegacy(t *testing.T) {
	// no props.active, legacy active=plays -> 播放记录 highlighted (aria only for plays).
	out := renderMemberNavBlock(t, map[string]any{"component": "member_nav"}, MemberNavRuntime{Active: "plays"})
	if !strings.Contains(out, `href="/user/plays" class="member-nav__link is-on" aria-current="page"`) {
		t.Fatal("legacy active=plays must highlight 播放记录 with aria-current")
	}
}

func testMemberNavVip(t *testing.T) {
	out := renderMemberNavBlock(t, map[string]any{"component": "member_nav"}, MemberNavRuntime{})
	// 充值中心 always carries the vip modifier.
	if !strings.Contains(out, `href="/user/buy" class="member-nav__link member-nav__link--vip"`) {
		t.Fatal("充值中心 must carry the vip modifier")
	}
	// active=cards -> 充值中心 is-on but no aria-current (cards is match-only).
	out = renderMemberNavBlock(t, map[string]any{"component": "member_nav", "props": map[string]any{"active": "cards"}}, MemberNavRuntime{})
	if !strings.Contains(out, `href="/user/buy" class="member-nav__link member-nav__link--vip is-on"`) {
		t.Fatal("active=cards must light 充值中心 (is-on)")
	}
	if strings.Contains(out, `href="/user/buy" class="member-nav__link member-nav__link--vip is-on" aria-current="page"`) {
		t.Fatal("active=cards must not add aria-current to 充值中心")
	}
}

func testMemberNavRoutes(t *testing.T) {
	rt := MemberNavRuntime{URL: func(model string) string { return "/member/" + model }}
	out := renderMemberNavBlock(t, map[string]any{"component": "member_nav"}, rt)
	if !strings.Contains(out, `href="/member/user/index"`) || !strings.Contains(out, `href="/member/user/orders"`) {
		t.Fatalf("routes: URL resolver not applied: %s", out)
	}
}

func testMemberNavSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/index",
		"regions": {
			"content": [{"component": "member_nav", "props": {"active": "index"}}]
		}
	}`)
	out := s.SanitizePbPage("user/index", page)
	b := blockByComponent(asPage(out), "content", "member_nav")
	if b == nil {
		t.Fatal("member_nav block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["active"] != "index" {
		t.Fatalf("sanitized active = %v, want index", props["active"])
	}
}
