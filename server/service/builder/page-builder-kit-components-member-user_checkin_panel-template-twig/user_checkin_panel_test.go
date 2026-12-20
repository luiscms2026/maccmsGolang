package usercheckinpaneltemplate

import (
	"bytes"
	"strings"
	"testing"
)

// helpers ---------------------------------------------------------------------

func renderCfg(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	return renderCfg(t, cfg)
}

// unescapeJSSlash decodes the html/template JS-string escape of "/" (\/) back
// to "/", so onerror-URL assertions can match the human-readable URL the
// browser evaluates.
func unescapeJSSlash(s string) string {
	return strings.ReplaceAll(s, `\/`, `/`)
}

// schema / metadata -----------------------------------------------------------

func TestSchemaEmpty(t *testing.T) {
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema() = %v, want empty (component.json props = {})", s)
	}
	p := DefaultProps()
	if p != (Props{}) {
		t.Fatalf("DefaultProps() = %+v, want empty Props", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if got := p.Normalize(); got != p {
		t.Fatalf("Normalize() = %+v, want identity", got)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "user_checkin_panel" {
		t.Fatalf("ID = %q, want user_checkin_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_checkin_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PageTypes) != 1 || m.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.PageTypes)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Requires)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0", len(m.Props))
	}
}

// render: guest shell (defaults, no resolvers) --------------------------------

func TestRenderGuestShell(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, want := range []string{
		`<div id="mac-user-checkin-root" data-component="user_checkin_panel"`,
		`data-coin-img="page-builder-components/_shared/img/recharge/recharge-coin.png"`,
		`data-check-ico="page-builder-components/user_checkin_panel/assets/img/checkin/milestone-check.png"`,
		`id="mac-user-checkin-hero" data-default-avatar="page-builder-components/user_checkin_panel/assets/img/member/touxiang.png"`,
		// guest (uid 0, no portrait resolver) → inline SVG fallback span.
		`class="uc-hero__avatar mac-avatar__img pb-avatar-fallback"`,
		`role="img" aria-label=""`,
		`data-pb-avatar-fallback="1"`,
		`<circle cx="48" cy="36" r="16" fill="#ffffff"/>`,
		// the static shell placeholders that script.js fills client-side.
		`data-lang="user_checkin_total_label">累计领取金币</p>`,
		`<span class="uc-hero__num">0</span>`,
		`data-lang="user_checkin_streak_before">已连续签到</span>`,
		`<strong class="uc-streak__num" id="mac-checkin-serial">0</strong>`,
		`data-lang="user_checkin_streak_after">天</span>`,
		`id="mac-checkin-next-hint"`,
		`data-lang="user_checkin_milestones_login" hidden>登录后查看签到里程碑</p>`,
		`id="mac-checkin-milestones-root" hidden`,
		`id="mac-checkin-cta-wrap"`,
		`data-lang="user_checkin_rules_title">签到规则</h2>`,
		`id="mac-checkin-rules-list"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("guest shell output missing %q:\n%s", want, out)
		}
	}
	// A guest renders no <img> avatar (the fallback span only) and no
	// data-pb-theme-avatar marker.
	if strings.Contains(out, `<img class="uc-hero__avatar`) {
		t.Errorf("guest must not render the <img> avatar:\n%s", out)
	}
	if strings.Contains(out, "data-pb-theme-avatar") {
		t.Errorf("guest must not render data-pb-theme-avatar:\n%s", out)
	}
	// The coin <img> is always present (src = the shared recharge-coin.png).
	if !strings.Contains(out, `<img class="uc-hero__coin-ico" src="page-builder-components/_shared/img/recharge/recharge-coin.png" width="22" height="22" alt="" decoding="async">`) {
		t.Errorf("coin img missing:\n%s", out)
	}
}

// render: path_tpl ------------------------------------------------------------

func TestRenderPathTpl(t *testing.T) {
	// A logged-in user (so the avatar renders the <img> branch, whose onerror
	// fallback URL also derives from path_tpl).
	out := render(t, Config{
		UserID:  1,
		PathTpl: "/theme/pb1551/",
		Resolvers: &Resolvers{
			Portrait: func(uid int64) string {
				if uid == 0 {
					return ""
				}
				return "/p/1.png"
			},
		},
	})
	for _, want := range []string{
		`data-coin-img="/theme/pb1551/page-builder-components/_shared/img/recharge/recharge-coin.png"`,
		`data-check-ico="/theme/pb1551/page-builder-components/user_checkin_panel/assets/img/checkin/milestone-check.png"`,
		`data-default-avatar="/theme/pb1551/page-builder-components/user_checkin_panel/assets/img/member/touxiang.png"`,
		`src="/theme/pb1551/page-builder-components/_shared/img/recharge/recharge-coin.png"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("path_tpl output missing %q:\n%s", want, out)
		}
	}
	// the avatar onerror fallback URL also uses path_tpl (html/template
	// JS-escapes "/" as "\/", which the browser decodes back to "/").
	if !strings.Contains(unescapeJSSlash(out), `this.src='/theme/pb1551/page-builder-components/_shared/img/avatar-default.svg'`) {
		t.Errorf("onerror fallback URL missing path_tpl prefix:\n%s", out)
	}
}

// render: logged-in user with a distinct uploaded portrait --------------------

func TestRenderLoggedInPortrait(t *testing.T) {
	cfg := Config{
		UserID: 42,
		Resolvers: &Resolvers{
			Portrait: func(uid int64) string {
				if uid == 0 {
					return "/images/touxiang.png"
				}
				return "/uploads/portrait/42.png"
			},
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `<img class="uc-hero__avatar mac-avatar__img" src="/uploads/portrait/42.png" alt="" width="56" height="56" decoding="async"`) {
		t.Errorf("logged-in portrait img missing:\n%s", out)
	}
	if !strings.Contains(unescapeJSSlash(out), `this.src='page-builder-components/_shared/img/avatar-default.svg'`) {
		t.Errorf("onerror fallback URL missing:\n%s", out)
	}
	// A real uploaded portrait is not the theme avatar → no marker, and no
	// fallback span.
	if strings.Contains(out, "data-pb-theme-avatar") {
		t.Errorf("uploaded portrait must not set data-pb-theme-avatar:\n%s", out)
	}
	if strings.Contains(out, "pb-avatar-fallback") {
		t.Errorf("uploaded portrait must not render the fallback span:\n%s", out)
	}
}

// render: theme-design default avatar (guest, no upload) ----------------------

func TestRenderThemeAvatarAbsolute(t *testing.T) {
	cfg := Config{
		UserID: 0,
		Resolvers: &Resolvers{
			Portrait:    func(uid int64) string { return "" },
			ThemeAvatar: func() string { return "https://cdn.example.com/avatar.png" },
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `src="https://cdn.example.com/avatar.png"`) {
		t.Errorf("absolute theme avatar src missing:\n%s", out)
	}
	if !strings.Contains(out, `data-pb-theme-avatar="1"`) {
		t.Errorf("theme avatar must set data-pb-theme-avatar=\"1\":\n%s", out)
	}
}

func TestRenderThemeAvatarSchemeVariants(t *testing.T) {
	for _, td := range []string{"http://a/b.png", "https://a/b.png", "//a/b.png", "/a/b.png"} {
		out := render(t, Config{
			Resolvers: &Resolvers{
				ThemeAvatar: func() string { return td },
			},
		})
		if !strings.Contains(out, `src="`+td+`"`) {
			t.Errorf("scheme variant %q: src missing:\n%s", td, out)
		}
	}
}

func TestRenderThemeAvatarRelative(t *testing.T) {
	cfg := Config{
		Resolvers: &Resolvers{
			ThemeAvatar: func() string { return "theme/avatar.png" },
			ImgURL:      func(s string) string { return "/cdn/" + s },
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `src="/cdn/theme/avatar.png"`) {
		t.Errorf("relative theme avatar must be mac_url_img-resolved:\n%s", out)
	}
}

// render: touxiang.png site default keeps the theme-avatar marker --------------

func TestRenderTouxiangKeepsSrc(t *testing.T) {
	cfg := Config{
		Resolvers: &Resolvers{
			Portrait: func(uid int64) string { return "static_new/images/touxiang.png" },
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `src="static_new/images/touxiang.png"`) {
		t.Errorf("touxiang.png src must be kept verbatim:\n%s", out)
	}
	if !strings.Contains(out, `data-pb-theme-avatar="1"`) {
		t.Errorf("touxiang.png must set data-pb-theme-avatar=\"1\":\n%s", out)
	}
}

// render: avatar-default / avatar-placeholder degrade to the fallback span -----

func TestRenderAvatarDefaultPlaceholderFallback(t *testing.T) {
	for _, src := range []string{
		"page-builder-components/_shared/img/avatar-default.svg",
		"avatar-placeholder.png",
		"",
	} {
		out := render(t, Config{
			Resolvers: &Resolvers{
				Portrait: func(uid int64) string { return src },
			},
		})
		if !strings.Contains(out, "pb-avatar-fallback") {
			t.Errorf("src %q must render the fallback span:\n%s", src, out)
		}
		if strings.Contains(out, `<img class="uc-hero__avatar`) {
			t.Errorf("src %q must not render the <img> avatar:\n%s", src, out)
		}
	}
}

// render: determinism ---------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{
		UserID:  7,
		PathTpl: "/t/",
		Resolvers: &Resolvers{
			Portrait:    func(uid int64) string { return "/p/7.png" },
			ThemeAvatar: func() string { return "" },
		},
	}
	first := render(t, cfg)
	second := render(t, cfg)
	if first != second {
		t.Fatalf("Render is non-deterministic for equal input")
	}
}

// render: escaping (negative cases) -------------------------------------------

func TestRenderEscapesHostilePathTpl(t *testing.T) {
	hostile := `<script>alert("x")</script>`
	out := render(t, Config{PathTpl: hostile})
	// The hostile path must never survive verbatim in any attribute.
	if strings.Contains(out, hostile) {
		t.Errorf("hostile path_tpl not escaped:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("hostile path_tpl must be HTML-escaped:\n%s", out)
	}
}

func TestRenderRejectsJSURLPortrait(t *testing.T) {
	out := render(t, Config{
		UserID: 1,
		Resolvers: &Resolvers{
			Portrait: func(uid int64) string {
				if uid == 0 {
					return ""
				}
				return "javascript:alert(1)"
			},
		},
	})
	// The portrait src goes through html/template's URL-scheme filter, so a
	// javascript: URL cannot survive.
	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: portrait src must be sanitized:\n%s", out)
	}
}

func TestRenderEscapesHostilePortraitQuote(t *testing.T) {
	hostile := `/p/1.png" onload="alert(3)`
	out := render(t, Config{
		UserID: 1,
		Resolvers: &Resolvers{
			Portrait: func(uid int64) string {
				if uid == 0 {
					return ""
				}
				return hostile
			},
		},
	})
	// The quote must not break out of the src attribute.
	if strings.Contains(out, `onload="alert(3)`) {
		t.Errorf("hostile portrait quote broke out of the attribute:\n%s", out)
	}
	if strings.Contains(out, hostile) {
		t.Errorf("hostile portrait not escaped:\n%s", out)
	}
}

func TestRenderEscapesHostileOnErrorQuote(t *testing.T) {
	hostile := `a'b`
	out := render(t, Config{PathTpl: hostile})
	// The single quote inside the onerror JS string is JS-escaped, so the raw
	// quote never appears (no attribute/JS breakout).
	if strings.Contains(out, "a'b") {
		t.Errorf("hostile path_tpl quote not JS-escaped in onerror:\n%s", out)
	}
}
