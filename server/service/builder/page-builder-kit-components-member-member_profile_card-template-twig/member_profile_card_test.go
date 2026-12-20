package memberprofilecard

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

// loggedInConfig returns a Config for user_id=42 with a name and group.
func loggedInConfig() Config {
	return Config{
		Props: DefaultProps(),
		User: User{
			UserID:   42,
			UserName: "测试用户",
			Group:    Group{GroupName: "黄金会员"},
		},
	}
}

// ---- component identity / schema fidelity ---------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "member_profile_card" {
		t.Fatalf("ID = %q, want member_profile_card", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_member_profile_card" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("Category/Kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if len(m.Props) != 0 {
		t.Fatalf("Props = %v, want empty (component.json props = {})", m.Props)
	}
	if len(m.PageTypes) != 1 || m.PageTypes[0] != "member" {
		t.Fatalf("PageTypes = %v, want [member]", m.PageTypes)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Requires)
	}
}

func TestSchemaEmpty(t *testing.T) {
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema() = %v, want empty (component.json props = {})", s)
	}
}

func TestPropsNoop(t *testing.T) {
	p := DefaultProps()
	if p.Normalize() != p {
		t.Fatalf("Normalize must be identity for empty props")
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate must return nil for empty props, got %v", err)
	}
}

// ---- guest branch (user_id 0 / unset user) --------------------------------

func TestRenderGuestDefault(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `<div class="member-profile member-profile--guest" data-component="member_profile_card">`) {
		t.Fatalf("guest render missing wrapper: %q", out)
	}
	if !strings.Contains(out, `data-lang="user_please_login"`) {
		t.Fatalf("guest render missing data-lang")
	}
	if !strings.Contains(out, `>请先登录</p>`) {
		t.Fatalf("guest render missing prompt text")
	}
}

func TestRenderGuestHasNoLoggedInMarkup(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{
		"member-profile__avatar",
		"member-profile__name",
		"member-profile__group",
		"member-profile__meta",
		`href="/user/info"`,
		`data-lang-title="user_zlxg"`,
		`title="资料修改"`,
		`<a class="member-profile"`,
	} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("guest render must not contain %q: %q", forbidden, out)
		}
	}
}

func TestRenderZeroUserIDIsGuest(t *testing.T) {
	// user_id 0 → the v11 guard user.user_id|default(0) is falsy, even when a
	// name/group is present.
	cfg := DefaultConfig()
	cfg.User = User{UserID: 0, UserName: "幽灵用户", Group: Group{GroupName: "会员"}}
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-profile member-profile--guest"`) {
		t.Fatalf("user_id 0 must render the guest branch: %q", out)
	}
	if strings.Contains(out, "幽灵用户") || strings.Contains(out, "会员") {
		t.Fatalf("guest branch must not render the name/group")
	}
}

// ---- logged-in branch (positive) ------------------------------------------

func TestRenderLoggedIn(t *testing.T) {
	out := render(t, loggedInConfig())
	if !strings.Contains(out, `<a class="member-profile" data-component="member_profile_card"`) {
		t.Fatalf("logged-in render missing wrapper: %q", out)
	}
	if strings.Contains(out, "member-profile--guest") {
		t.Fatalf("logged-in render must not carry the guest modifier")
	}
	if !strings.Contains(out, `href="/user/info"`) {
		t.Fatalf("logged-in render missing default href")
	}
	if !strings.Contains(out, `data-lang-title="user_zlxg"`) {
		t.Fatalf("logged-in render missing data-lang-title")
	}
	if !strings.Contains(out, `title="资料修改"`) {
		t.Fatalf("logged-in render missing title")
	}
	if !strings.Contains(out, `>测试用户</strong>`) {
		t.Fatalf("logged-in render missing user name")
	}
	if !strings.Contains(out, `>黄金会员</span>`) {
		t.Fatalf("logged-in render missing group name")
	}
}

func TestRenderLoggedInNoAvatarWhenResolverNil(t *testing.T) {
	// nil resolver → the shared avatar partial is unavailable → no avatar
	// markup, but the name/group meta still renders.
	out := render(t, loggedInConfig())
	if strings.Contains(out, "member-profile__avatar") {
		t.Fatalf("nil resolver must not render avatar markup: %q", out)
	}
	if !strings.Contains(out, `>测试用户</strong>`) {
		t.Fatalf("meta must render even without the avatar resolver: %q", out)
	}
}

func TestRenderLoggedInAvatarResolver(t *testing.T) {
	cfg := loggedInConfig()
	cfg.Resolvers = &Resolvers{
		Avatar: func(uid int64, class string, size int) string {
			if uid != 42 || class != "member-profile__avatar" || size != 44 {
				t.Fatalf("avatar args = (%d,%q,%d), want (42,member-profile__avatar,44)", uid, class, size)
			}
			return `<img class="member-profile__avatar" data-avatar>`
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="member-profile__avatar" data-avatar>`) {
		t.Fatalf("avatar resolver output missing: %q", out)
	}
}

func TestRenderLoggedInEmptyGroup(t *testing.T) {
	cfg := loggedInConfig()
	cfg.User.Group = Group{}
	out := render(t, cfg)
	// the group span always renders; an empty group_name → empty label
	if !strings.Contains(out, `<span class="member-profile__group"></span>`) {
		t.Fatalf("empty group must render an empty group span: %q", out)
	}
}

// ---- URL resolver ----------------------------------------------------------

func TestRenderURLResolverOverride(t *testing.T) {
	cfg := loggedInConfig()
	cfg.Resolvers = &Resolvers{
		URL: func(action string) string {
			if action != "user/info" {
				t.Fatalf("URL action = %q, want user/info", action)
			}
			return "https://example.test/u/info"
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `href="https://example.test/u/info"`) {
		t.Fatalf("URL resolver must override the href: %q", out)
	}
}

// ---- escaping (negative cases) ---------------------------------------------

func TestRenderEscapesUserNameAndGroup(t *testing.T) {
	cfg := loggedInConfig()
	cfg.User.UserName = `<script>alert(1)</script>`
	cfg.User.Group = Group{GroupName: `"><img src=x onerror=alert(2)>`}
	out := render(t, cfg)
	if strings.Contains(out, "<script>") {
		t.Fatalf("user name must be HTML-escaped: %q", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("user name must escape to &lt;script&gt;: %q", out)
	}
	if strings.Contains(out, `<img src=x`) {
		t.Fatalf("group name must be HTML-escaped: %q", out)
	}
}

func TestRenderEscapesHref(t *testing.T) {
	cfg := loggedInConfig()
	cfg.Resolvers = &Resolvers{
		URL: func(action string) string { return `javascript:alert(1)` },
	}
	out := render(t, cfg)
	// html/template URL context neutralizes the javascript: scheme.
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("href must not keep the javascript: scheme: %q", out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	first := render(t, loggedInConfig())
	for i := 0; i < 3; i++ {
		if got := render(t, loggedInConfig()); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, loggedInConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "user_avatar.twig"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
