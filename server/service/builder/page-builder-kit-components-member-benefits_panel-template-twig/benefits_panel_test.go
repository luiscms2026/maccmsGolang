package benefitspanel

import (
	"bytes"
	"strings"
	"testing"
)

// fixed "now" for deterministic VIP comparisons (2025-01-01 00:00:00 UTC).
const (
	nowFixed   = int64(1735689600) // 2025-01-01
	endFuture  = int64(1738368000) // 2025-02-01, "2025-02-01"
	endPast    = int64(1733097600) // 2024-12-02, <= now
	endFutureD = "2025-02-01"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func loggedInUser() User {
	return User{UserID: 7, Group: &Group{GroupName: "VIP会员", GroupID: "1"}, UserPoints: 100, UserEndTime: endFuture}
}

func cfgAt(now int64, mutate func(*Config)) Config {
	cfg := Config{
		Props:  DefaultProps(),
		User:   loggedInUser(),
		Routes: DefaultRoutes(),
		Now:    now,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return cfg
}

// schema ----------------------------------------------------------------------

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("Schema() has %d props, want 1", len(s))
	}
	variant, ok := s["variant"]
	if !ok {
		t.Fatalf("variant prop missing from Schema(): %v", s)
	}
	if variant.Type != "enum" {
		t.Fatalf("variant type = %q, want enum", variant.Type)
	}
	if variant.Default != VariantDefault {
		t.Fatalf("variant default = %v, want %q", variant.Default, VariantDefault)
	}
	if variant.Trait != "member_visual" {
		t.Fatalf("variant trait = %q, want member_visual", variant.Trait)
	}
	if len(variant.Values) != 2 || variant.Values[0] != "default" || variant.Values[1] != "minimal" {
		t.Fatalf("variant values = %v, want [default minimal]", variant.Values)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "benefits_panel" {
		t.Fatalf("ID = %q, want benefits_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_benefits_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Context.Requires)
	}
	if len(m.Props) != 1 {
		t.Fatalf("meta props = %d, want 1", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	if got := DefaultProps(); got != (Props{Variant: "default"}) {
		t.Fatalf("DefaultProps() = %+v, want variant default", got)
	}
}

// normalize -------------------------------------------------------------------

func TestNormalizeProps(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "default"},
		{"default", "default"},
		{"minimal", "minimal"},
		{"foo", "default"},
		{"DEFAULT", "default"},
		{"Minimal", "default"},
		{" default", "default"},
	}
	for _, c := range cases {
		if got := NormalizeProps(Props{Variant: c.in}).Variant; got != c.want {
			t.Errorf("NormalizeProps(%q).Variant = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPropsValidate(t *testing.T) {
	for _, v := range []string{"", "default", "minimal"} {
		if err := (Props{Variant: v}).Validate(); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"foo", "DEFAULT", "Minimal", "minimal "} {
		if err := (Props{Variant: v}).Validate(); err == nil {
			t.Errorf("Validate(%q) = nil, want error", v)
		}
	}
}

// guest branch ----------------------------------------------------------------

func TestRenderGuest(t *testing.T) {
	out := render(t, Config{
		Props:  DefaultProps(),
		User:   User{UserID: 0},
		Routes: DefaultRoutes(),
		Now:    nowFixed,
	})
	for _, want := range []string{
		`class="pb-benefits pb-benefits--guest pb-benefits--default"`,
		`data-component="benefits_panel"`,
		`data-lang="user_login_to_view_benefits"`,
		`请先登录后查看会员权益`,
		`href="/user/login"`,
		`data-lang="string_login"`,
		`登录`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("guest output missing %q:\n%s", want, out)
		}
	}
	// guest branch must not render the hero stats or the upgrade CTA.
	for _, forbidden := range []string{"pb-benefits__stats", "pb-benefits__cta", "user_jf", "/user/upgrade"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("guest output must not contain %q:\n%s", forbidden, out)
		}
	}
}

func TestRenderGuestMinimal(t *testing.T) {
	out := render(t, Config{
		Props:  Props{Variant: "minimal"},
		User:   User{UserID: 0},
		Routes: DefaultRoutes(),
		Now:    nowFixed,
	})
	if !strings.Contains(out, `class="pb-benefits pb-benefits--guest pb-benefits--minimal"`) {
		t.Errorf("guest minimal class missing:\n%s", out)
	}
}

// logged-in branch ------------------------------------------------------------

func TestRenderLoggedIn(t *testing.T) {
	out := render(t, cfgAt(nowFixed, nil))
	for _, want := range []string{
		`class="pb-benefits pb-benefits--default"`,
		`data-component="benefits_panel"`,
		`aria-labelledby="pb-benefits-title"`,
		`<h2 id="pb-benefits-title" class="pb-benefits__name">VIP会员</h2>`,
		`data-lang="user_hyqy"`,
		`data-lang="benefits_desc"`,
		`role="list"`,
		`data-lang="user_jf"`,
		`data-lang="string_user_group"`,
		`href="/user/upgrade"`,
		`data-lang="play_mssj"`,
		`data-lang="benefits_vip_cta"`,
		`data-lang-aria-label="benefits_actions_aria"`,
		`aria-label="会员权益操作"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logged-in output missing %q:\n%s", want, out)
		}
	}
	// logged-in branch must not render the guest prompt.
	if strings.Contains(out, "pb-benefits--guest") {
		t.Errorf("logged-in output must not contain guest class:\n%s", out)
	}
}

func TestRenderPoints(t *testing.T) {
	out := render(t, cfgAt(nowFixed, func(c *Config) { c.User.UserPoints = 888 }))
	if !strings.Contains(out, `<span class="pb-benefits__stat-val">888</span>`) {
		t.Errorf("points value missing:\n%s", out)
	}
}

// group name fallback ---------------------------------------------------------

func TestRenderGroupNameDefault(t *testing.T) {
	// No group object -> 默认会员 fallback in both the h2 and the stat.
	out := render(t, cfgAt(nowFixed, func(c *Config) { c.User.Group = nil }))
	if !strings.Contains(out, `<h2 id="pb-benefits-title" class="pb-benefits__name"><span data-lang="pb_default_member">默认会员</span></h2>`) {
		t.Errorf("default member h2 missing:\n%s", out)
	}
	if strings.Count(out, `data-lang="pb_default_member"`) != 2 {
		t.Errorf("default member span count = %d, want 2 (h2 + stat):\n%s",
			strings.Count(out, `data-lang="pb_default_member"`), out)
	}
}

func TestRenderGroupNameEmptyString(t *testing.T) {
	// A group object whose group_name is empty also falls back to 默认会员.
	out := render(t, cfgAt(nowFixed, func(c *Config) {
		c.User.Group = &Group{GroupName: "", GroupID: "1"}
	}))
	if !strings.Contains(out, `>默认会员</span>`) {
		t.Errorf("empty group_name must fall back to 默认会员:\n%s", out)
	}
}

// VIP status ------------------------------------------------------------------

func TestRenderVIPNotOpen(t *testing.T) {
	cases := []struct {
		name string
		u    User
	}{
		{"no group", User{UserID: 1}},
		{"group id 2", User{UserID: 1, Group: &Group{GroupID: "2"}, UserEndTime: endFuture}},
		{"group id 1", User{UserID: 1, Group: &Group{GroupID: "1"}, UserEndTime: endFuture}},
		{"vip group but no end time", User{UserID: 1, Group: &Group{GroupID: "3"}}},
		{"vip group but expired", User{UserID: 1, Group: &Group{GroupID: "3"}, UserEndTime: endPast}},
		{"non-numeric group id", User{UserID: 1, Group: &Group{GroupID: "abc"}, UserEndTime: endFuture}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := render(t, cfgAt(nowFixed, func(cfg *Config) { cfg.User = c.u }))
			for _, want := range []string{
				`data-lang="user_vip_not_open"`,
				`未开通会员`,
				`data-lang="user_vip_state"`,
				`会员状态`,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("VIP-not-open output missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "user_dqsj") || strings.Contains(out, "到期时间") {
				t.Errorf("must not show expiry when VIP inactive:\n%s", out)
			}
		})
	}
}

func TestRenderVIPActive(t *testing.T) {
	cases := []struct {
		name string
		u    User
	}{
		{"group id 3", User{UserID: 1, Group: &Group{GroupID: "3"}, UserEndTime: endFuture}},
		{"comma-separated 1,3", User{UserID: 1, Group: &Group{GroupID: "1,3"}, UserEndTime: endFuture}},
		{"fallback group_id", User{UserID: 1, Group: &Group{GroupID: ""}, GroupID: "3", UserEndTime: endFuture}},
		{"no group object, legacy group_id", User{UserID: 1, GroupID: "5", UserEndTime: endFuture}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := render(t, cfgAt(nowFixed, func(cfg *Config) { cfg.User = c.u }))
			for _, want := range []string{
				`data-lang="user_dqsj"`,
				`到期时间`,
				`pb-benefits__stat-val--date`,
				endFutureD,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("VIP-active output missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "user_vip_not_open") {
				t.Errorf("must not show 未开通会员 when VIP active:\n%s", out)
			}
		})
	}
}

// variant ---------------------------------------------------------------------

func TestRenderVariantMinimal(t *testing.T) {
	out := render(t, cfgAt(nowFixed, func(c *Config) { c.Props.Variant = "minimal" }))
	if !strings.Contains(out, `class="pb-benefits pb-benefits--minimal"`) {
		t.Errorf("minimal class missing:\n%s", out)
	}
}

func TestRenderUnknownVariantCoerced(t *testing.T) {
	// Template: {% if variant != 'minimal' %}{% set variant = 'default' %}.
	out := render(t, cfgAt(nowFixed, func(c *Config) { c.Props.Variant = "weird" }))
	if !strings.Contains(out, `class="pb-benefits pb-benefits--default"`) {
		t.Errorf("unknown variant must coerce to default:\n%s", out)
	}
}

// routes ----------------------------------------------------------------------

func TestRenderDefaultRoutes(t *testing.T) {
	out := render(t, cfgAt(nowFixed, nil))
	if !strings.Contains(out, `href="/user/upgrade"`) {
		t.Errorf("default upgrade URL missing:\n%s", out)
	}
}

func TestRenderCustomRoutes(t *testing.T) {
	routes := Routes{Upgrade: "/zh-Hans/user/upgrade", Login: "/zh-Hans/user/login"}
	// Logged-in branch renders the upgrade CTA.
	out := render(t, cfgAt(nowFixed, func(c *Config) { c.Routes = routes }))
	if !strings.Contains(out, `href="/zh-Hans/user/upgrade"`) {
		t.Errorf("custom upgrade URL missing:\n%s", out)
	}
	// Guest branch renders the login link.
	out = render(t, cfgAt(nowFixed, func(c *Config) {
		c.Routes = routes
		c.User = User{UserID: 0}
	}))
	if !strings.Contains(out, `href="/zh-Hans/user/login"`) {
		t.Errorf("custom login URL missing:\n%s", out)
	}
}

// escaping --------------------------------------------------------------------

func TestRenderEscapesGroupName(t *testing.T) {
	out := render(t, cfgAt(nowFixed, func(c *Config) {
		c.User.Group = &Group{GroupName: `<script>alert('x')</script>`, GroupID: "1"}
	}))
	if strings.Contains(out, "<script>") {
		t.Errorf("group name not escaped, raw <script> present:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("group name not HTML-escaped:\n%s", out)
	}
}

func TestRenderEscapesRoute(t *testing.T) {
	out := render(t, cfgAt(nowFixed, func(c *Config) {
		c.Routes.Upgrade = `/user/upgrade?next=" onmouseover="x`
	}))
	if strings.Contains(out, `onmouseover="`) {
		t.Errorf("route not URL-escaped:\n%s", out)
	}
}

// hygiene ---------------------------------------------------------------------

func TestRenderNoTemplateArtifacts(t *testing.T) {
	out := render(t, cfgAt(nowFixed, nil))
	for _, forbidden := range []string{"{%", "{{", "{% if", "<?", "<?php"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output must not contain %q (Twig/PHP residue):\n%s", forbidden, out)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := cfgAt(nowFixed, nil)
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render is not deterministic: call %d differs", i+2)
		}
	}
}

func TestRenderGuestDeterministic(t *testing.T) {
	cfg := cfgAt(nowFixed, func(c *Config) { c.User = User{UserID: 0} })
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("guest render is not deterministic: call %d differs", i+2)
		}
	}
}

// model helpers ---------------------------------------------------------------

func TestGroupIDChain(t *testing.T) {
	cases := []struct {
		name string
		u    User
		want string
	}{
		{"no group", User{}, ""},
		{"group id wins", User{Group: &Group{GroupID: "1,3"}, GroupID: "9"}, "1,3"},
		{"empty group id falls back", User{Group: &Group{GroupID: ""}, GroupID: "9"}, "9"},
		{"legacy only", User{GroupID: "9"}, "9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.u.groupIDChain(); got != c.want {
				t.Errorf("groupIDChain() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestVipEndAt(t *testing.T) {
	cases := []struct {
		name string
		u    User
		want int64
	}{
		{"empty", User{}, 0},
		{"group 2 not vip", User{Group: &Group{GroupID: "2"}, UserEndTime: endFuture}, 0},
		{"group 3 vip", User{Group: &Group{GroupID: "3"}, UserEndTime: endFuture}, endFuture},
		{"comma any > 2", User{Group: &Group{GroupID: "1,2,3"}, UserEndTime: endFuture}, endFuture},
		{"non-numeric", User{Group: &Group{GroupID: "x"}, UserEndTime: endFuture}, 0},
		{"no end time", User{Group: &Group{GroupID: "3"}}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.u.vipEndAt(); got != c.want {
				t.Errorf("vipEndAt() = %d, want %d", got, c.want)
			}
		})
	}
}

func TestVipActive(t *testing.T) {
	u := User{Group: &Group{GroupID: "3"}, UserEndTime: endFuture}
	if !u.vipActive(nowFixed) {
		t.Errorf("vipActive(now) = false, want true (end %d > now %d)", endFuture, nowFixed)
	}
	if u.vipActive(endFuture) {
		t.Errorf("vipActive(end) = true, want false (strictly greater)")
	}
	if u.vipActive(endFuture + 1) {
		t.Errorf("vipActive(end+1) = true, want false")
	}
}

func TestFormatDate(t *testing.T) {
	if got := formatDate(endFuture); got != endFutureD {
		t.Errorf("formatDate(%d) = %q, want %q", endFuture, got, endFutureD)
	}
	if got := formatDate(0); got != "1970-01-01" {
		t.Errorf("formatDate(0) = %q, want 1970-01-01", got)
	}
}
