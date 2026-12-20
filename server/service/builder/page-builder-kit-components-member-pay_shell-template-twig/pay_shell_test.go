package payshell

import (
	"bytes"
	"html/template"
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
	if m.ID != "pay_shell" {
		t.Fatalf("ID = %q, want pay_shell", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_pay_shell" {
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
	if len(s) != 2 {
		t.Fatalf("schema prop count = %d, want 2", len(s))
	}

	dt := s["default_tab"]
	if dt.Type != "enum" || dt.Trait != "default_tab" {
		t.Fatalf("default_tab schema = %+v", dt)
	}
	if dt.Default != "recharge" {
		t.Fatalf("default_tab default = %v, want recharge", dt.Default)
	}
	if len(dt.Values) != 2 || dt.Values[0] != "recharge" || dt.Values[1] != "upgrade" {
		t.Fatalf("default_tab values = %v, want [recharge upgrade]", dt.Values)
	}

	v := s["variant"]
	if v.Type != "enum" || v.Trait != "member_visual" {
		t.Fatalf("variant schema = %+v", v)
	}
	if v.Default != "default" {
		t.Fatalf("variant default = %v, want default", v.Default)
	}
	if len(v.Values) != 2 || v.Values[0] != "default" || v.Values[1] != "minimal" {
		t.Fatalf("variant values = %v, want [default minimal]", v.Values)
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefault(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, want := range []string{
		`id="mac-user-buy-root"`,
		`class="member-pay-root member-pay-root--default member-wrap member-wrap--recharge member-wrap--user-upgrade"`,
		`data-component="pay_shell"`,
		`data-default-tab="recharge"`,
		`data-url-login="/user/login"`,
		`data-url-user-upgrade="/user/upgrade"`,
		`data-is-login="0"`,
		`data-url-recharge-config="/api.php/payment/get_config"`,
		`data-url-buy="/api.php/order/create"`,
		`data-url-order-detail="/api.php/order/get_detail"`,
		`data-url-gopay="/api.php/payment/gopay"`,
		`data-url-order-query="/api.php/order/check_status"`,
		`data-url-upgrade-data="/api.php/user/ajax_upgrade_data"`,
		`data-url-benefits="/user/benefits"`,
		`data-path-tpl=""`,
		`data-upgrade-img-base="page-builder-components/_shared/img/upgrade/"`,
		`data-recharge-img-base="page-builder-components/_shared/img/recharge/"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q\n---\n%s", want, out)
		}
	}

	// nav links with fixed labels, data-lang and hrefs
	for _, want := range []string{
		`<nav class="member-pay-links" data-lang-aria-label="pay_shell_recharge_aria" aria-label="充值相关">`,
		`href="/user/orders" data-lang="user_recharge_record"`,
		`href="/user/cards" data-lang="string_user_card"`,
		`href="/user/benefits" data-lang="user_my_benefits"`,
		`>充值记录</a>`,
		`>卡密充值</a>`,
		`>我的权益</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q", want)
		}
	}

	// panels wrapper always present
	if !strings.Contains(out, `class="member-pay-panels user-buy-upgrade-panels"`) {
		t.Fatalf("default render missing panels wrapper")
	}

	// no contact-service block when contact URL is empty
	if strings.Contains(out, "member-pay-service") {
		t.Fatalf("default render must not emit member-pay-service with empty contact URL")
	}

	// six entry scripts in fixed order
	order := []string{
		"pay-qrcode.js", "member-pay.js", "coupon.js",
		"upgrade-ajax.js", "seckill.js", "upgrade-submit.js",
	}
	idx := -1
	for _, src := range order {
		want := `src="page-builder-components/pay_shell/assets/js/` + src + `" defer`
		i := strings.Index(out, want)
		if i < 0 {
			t.Fatalf("default render missing script %q", want)
		}
		if i <= idx {
			t.Fatalf("scripts out of order at %q", src)
		}
		idx = i
	}
}

// ---- variant ---------------------------------------------------------------

func TestRenderVariantMinimal(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Variant = VariantMinimal
	out := render(t, cfg)
	if !strings.Contains(out, `class="member-pay-root member-pay-root--minimal`) {
		t.Fatalf("minimal variant render missing modifier: %q", out)
	}
	if strings.Contains(out, `member-pay-root--default`) {
		t.Fatalf("minimal variant must not carry --default")
	}
}

func TestRenderVariantInvalidClampsToDefault(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Variant = "bogus"
	out := render(t, cfg)
	// the template clamps any non-"minimal" value (incl. unknown) to "default"
	if !strings.Contains(out, `member-pay-root--default`) {
		t.Fatalf("invalid variant must clamp to --default: %q", out)
	}
	if strings.Contains(out, `member-pay-root--bogus`) {
		t.Fatalf("invalid variant value must never appear in the class")
	}
}

// ---- default_tab -----------------------------------------------------------

func TestRenderDefaultTabUpgrade(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.DefaultTab = DefaultTabUpgrade
	out := render(t, cfg)
	if !strings.Contains(out, `data-default-tab="upgrade"`) {
		t.Fatalf("upgrade default_tab render missing: %q", out)
	}
}

func TestRenderLegacyPayDefaultTab(t *testing.T) {
	cfg := Config{
		Props:  Props{}, // default_tab unset
		Legacy: Legacy{PayDefaultTab: DefaultTabUpgrade},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `data-default-tab="upgrade"`) {
		t.Fatalf("legacy pay_default_tab must drive the default tab: %q", out)
	}
}

func TestRenderPropsDefaultTabBeatsLegacy(t *testing.T) {
	cfg := Config{
		Props:  Props{DefaultTab: DefaultTabRecharge},
		Legacy: Legacy{PayDefaultTab: DefaultTabUpgrade},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `data-default-tab="recharge"`) {
		t.Fatalf("props.default_tab must beat legacy pay_default_tab: %q", out)
	}
}

// ---- login state -----------------------------------------------------------

func TestRenderLoginState(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{IsLogin: true}
	out := render(t, cfg)
	if !strings.Contains(out, `data-is-login="1"`) {
		t.Fatalf("logged-in state must render data-is-login=1: %q", out)
	}
}

// ---- contact service -------------------------------------------------------

func TestRenderContactService(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{ContactURL: "https://example.com/support"}
	out := render(t, cfg)
	for _, want := range []string{
		`<div class="member-pay-service">`,
		`<a class="member-pay-service__link" href="https://example.com/support" target="_blank" rel="noopener noreferrer">`,
		`src="page-builder-components/_shared/img/contact-service.png"`,
		`>联系客服</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("contact service render missing %q\n---\n%s", want, out)
		}
	}
}

func TestRenderContactServiceEmptyHidden(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{ContactURL: ""}
	out := render(t, cfg)
	if strings.Contains(out, "member-pay-service") {
		t.Fatalf("empty contact URL must hide member-pay-service")
	}
}

// ---- path / path_tpl resolvers ---------------------------------------------

func TestRenderCustomPathAndPathTpl(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{
		Path:    "/base/",
		PathTpl: "/theme/default/",
		URL: func(action string) string {
			return "/custom/" + strings.Trim(action, "/")
		},
	}
	out := render(t, cfg)
	for _, want := range []string{
		`data-url-recharge-config="base/api.php/payment/get_config"`, // trim('/') of /base/
		`data-path-tpl="/theme/default/"`,
		`data-upgrade-img-base="/theme/default/page-builder-components/_shared/img/upgrade/"`,
		`data-recharge-img-base="/theme/default/page-builder-components/_shared/img/recharge/"`,
		`src="/theme/default/page-builder-components/pay_shell/assets/js/member-pay.js" defer`,
		`data-url-login="/custom/user/login"`, // resolver URL wins
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("custom path/path_tpl render missing %q\n---\n%s", want, out)
		}
	}
}

// ---- shared panels injection ----------------------------------------------

func TestRenderSharedPanelsInjected(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{
		Panels: Panels{
			PayTabs:     template.HTML(`<div class="member-pay-top">tabs</div>`),
			Recharge:    template.HTML(`<div class="member-pay-panel--recharge">recharge</div>`),
			Vip:         template.HTML(`<div class="member-pay-panel--upgrade">vip</div>`),
			PayOverlay:  template.HTML(`<div class="member-pay-overlay">overlay</div>`),
			PayIconsTpl: template.HTML(`<div id="buyPayIconsTpl">icons</div>`),
		},
	}
	out := render(t, cfg)
	for _, want := range []string{
		`<div class="member-pay-top">tabs</div>`,
		`<div class="member-pay-panel--recharge">recharge</div>`,
		`<div class="member-pay-panel--upgrade">vip</div>`,
		`<div class="member-pay-overlay">overlay</div>`,
		`<div id="buyPayIconsTpl">icons</div>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("injected panel missing %q", want)
		}
	}
	// recharge/vip must land inside the panels wrapper, overlay after it closes
	panelsOpen := strings.Index(out, `class="member-pay-panels user-buy-upgrade-panels"`)
	recharge := strings.Index(out, `recharge</div>`)
	vip := strings.Index(out, `vip</div>`)
	overlay := strings.Index(out, `class="member-pay-overlay">overlay</div>`)
	if panelsOpen < 0 || recharge < 0 || vip < 0 || overlay < 0 {
		t.Fatalf("missing injected panel markers:\n%s", out)
	}
	if !(panelsOpen < recharge && recharge < vip && vip < overlay) {
		t.Fatalf("panels out of order: panelsOpen=%d recharge=%d vip=%d overlay=%d\n%s",
			panelsOpen, recharge, vip, overlay, out)
	}
}

// ---- escaping --------------------------------------------------------------

func TestRenderEscapesContactURL(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{ContactURL: `https://x.com/a" onmouseover="alert(1)`}
	out := render(t, cfg)
	// html/template URL context percent-encodes the injected double-quotes and
	// space, so the href attribute stays a single quoted value and no
	// `" onmouseover="` attribute breakout can form.
	if strings.Contains(out, `" onmouseover`) {
		t.Fatalf("contact URL must be escaped, got attribute breakout: %q", out)
	}
	if strings.Contains(out, `"alert(1)`) {
		t.Fatalf("contact URL payload quote must be escaped, got raw quote: %q", out)
	}
	if !strings.Contains(out, `%22`) {
		t.Fatalf("contact URL quote must be percent-encoded to %%22: %q", out)
	}
}

func TestRenderEscapesDefaultTab(t *testing.T) {
	// default_tab is the one unclamped pass-through field (the template only
	// applies |default, no enum clamp); a hostile value must still be escaped
	// in the data-default-tab attribute.
	cfg := DefaultConfig()
	cfg.Props.DefaultTab = `recharge" onmouseover="alert(1)`
	out := render(t, cfg)
	if strings.Contains(out, `" onmouseover`) {
		t.Fatalf("default_tab must be escaped, got attribute breakout: %q", out)
	}
}

func TestRenderEscapesPathTpl(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Resolvers = &Resolvers{PathTpl: `/x" onmouseover="alert(1)/`}
	out := render(t, cfg)
	if strings.Contains(out, `onmouseover="`) {
		t.Fatalf("path_tpl must be escaped, got attribute breakout: %q", out)
	}
}

// ---- validation (negative cases) ------------------------------------------

func TestValidateDefaultTab(t *testing.T) {
	for _, c := range []struct {
		v  string
		ok bool
	}{
		{"", true},
		{"recharge", true},
		{"upgrade", true},
		{"bogus", false},
	} {
		err := (Props{DefaultTab: c.v}).Validate()
		if c.ok && err != nil {
			t.Fatalf("default_tab %q: unexpected error %v", c.v, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("default_tab %q: expected error, got nil", c.v)
		}
	}
}

func TestValidateVariant(t *testing.T) {
	for _, c := range []struct {
		v  string
		ok bool
	}{
		{"", true},
		{"default", true},
		{"minimal", true},
		{"compact", false},
	} {
		err := (Props{Variant: c.v}).Validate()
		if c.ok && err != nil {
			t.Fatalf("variant %q: unexpected error %v", c.v, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("variant %q: expected error, got nil", c.v)
		}
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "maccms.", "tplconfig."} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
