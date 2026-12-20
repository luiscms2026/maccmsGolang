package usercashpanel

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
	if m.ID != "user_cash_panel" {
		t.Fatalf("ID = %q, want user_cash_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_cash_panel" {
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

// api-base unit ---------------------------------------------------------------

func TestAPIBase(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/", "/api.php"},
		{"/sub/", "/sub/api.php"},
		{"", "/api.php"},
		{"https://example.com/", "https://example.com/api.php"},
	}
	for _, c := range cases {
		if got := apiBase(c.in); got != c.want {
			t.Errorf("apiBase(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// render: shell / form / history (positive) ------------------------------------

func TestRenderDefault(t *testing.T) {
	out := render(t, Config{})
	for _, want := range []string{
		`<div id="mac-user-cash-root" data-component="user_cash_panel" data-api-base="/api.php">`,
		`<header class="member-card__head">`,
		`<h2 class="member-card__title" data-lang="user_jftx">金币提现</h2>`,
		`<nav class="member-tabs member-tabs--cash" aria-label="提现选项" data-aria-label="pb_cash_tabs_aria">`,
		`<button type="button" class="member-tabs__item label-item active" data-step="1" data-lang="user_wytx">我要提现</button>`,
		`<button type="button" class="member-tabs__item label-item" data-step="2" data-lang="user_txjl">提现记录</button>`,
		`<div class="label-one show-content">`,
		`<form class="member-form" id="fm" method="post" action="">`,
		`<span class="member-form__label" data-lang="user_khh">开户行</span>`,
		`<input type="text" name="cash_bank_name" data-lang-placeholder="user_khh" placeholder="开户行">`,
		`<span class="member-form__label" data-lang="user_zh">账号</span>`,
		`<input type="text" name="cash_bank_no" data-lang-placeholder="user_zhanghao" placeholder="账号">`,
		`<span class="member-form__label" data-lang="user_skr">收款人</span>`,
		`<input type="text" name="cash_payee_name" data-lang-placeholder="user_skr" placeholder="收款人">`,
		`<span class="member-form__label" data-lang="user_je">金额</span>`,
		`<input type="text" name="cash_money" data-lang-placeholder="user_txje" placeholder="提现金额">`,
		`<button type="button" class="member-form__submit" id="btn_submit" data-lang="string_tj">提交</button>`,
		`<div class="label-two noshow-content">`,
		`<p class="mac-cash-loading muted" style="display:none" data-lang="string_topic_feed_loading">加载中…</p>`,
		`<ul class="order__list clearfix member-rows" data-mac-cash-list></ul>`,
		`<div class="member-page" data-mac-cash-page></div>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderCustomPath(t *testing.T) {
	out := render(t, Config{Path: "/sub/"})
	if !strings.Contains(out, `data-api-base="/sub/api.php"`) {
		t.Errorf("custom path data-api-base missing:\n%s", out)
	}
	if strings.Contains(out, `data-api-base="/api.php"`) {
		t.Errorf("default data-api-base must not appear when a custom path is set:\n%s", out)
	}
}

func TestRenderDefaultConfig(t *testing.T) {
	a := render(t, DefaultConfig())
	b := render(t, Config{})
	if a != b {
		t.Fatalf("DefaultConfig() render differs from zero Config render")
	}
	if !strings.Contains(a, `data-api-base="/api.php"`) {
		t.Fatalf("DefaultConfig must render the /api.php base:\n%s", a)
	}
}

// render: static contract (the script.js keys) ---------------------------------

func TestRenderScriptContract(t *testing.T) {
	out := render(t, Config{})
	// Exactly two tabs, exactly one active (data-step=1).
	if got := strings.Count(out, "member-tabs__item label-item"); got != 2 {
		t.Errorf("tab count = %d, want 2:\n%s", got, out)
	}
	if got := strings.Count(out, "active"); got != 1 {
		t.Errorf("active modifier count = %d, want 1:\n%s", got, out)
	}
	// The form pane is shown, the history pane is hidden (v11 initial state).
	if !strings.Contains(out, `class="label-one show-content"`) {
		t.Errorf("form pane must carry show-content:\n%s", out)
	}
	if !strings.Contains(out, `class="label-two noshow-content"`) {
		t.Errorf("history pane must carry noshow-content:\n%s", out)
	}
	// The four form inputs and the submit button carry the exact name/id the
	// script.js reads.
	for _, name := range []string{"cash_bank_name", "cash_bank_no", "cash_payee_name", "cash_money"} {
		if !strings.Contains(out, `name="`+name+`"`) {
			t.Errorf("missing input name %q:\n%s", name, out)
		}
	}
	if !strings.Contains(out, `id="btn_submit"`) {
		t.Errorf("submit button id missing:\n%s", out)
	}
	// The history list and pager containers are present and empty (client fills
	// them).
	if !strings.Contains(out, `<ul class="order__list clearfix member-rows" data-mac-cash-list></ul>`) {
		t.Errorf("history list container missing/not empty:\n%s", out)
	}
	if !strings.Contains(out, `<div class="member-page" data-mac-cash-page></div>`) {
		t.Errorf("pager container missing/not empty:\n%s", out)
	}
}

// render: escaping (negative) --------------------------------------------------

func TestRenderEscapesHostilePath(t *testing.T) {
	hostile := `"><script>alert(1)</script>`
	out := render(t, Config{Path: hostile})
	if strings.Contains(out, "<script>") || strings.Contains(out, hostile) {
		t.Errorf("hostile path not escaped:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("hostile path must be HTML-escaped in the attribute:\n%s", out)
	}
}

func TestRenderEscapesQuoteBreakout(t *testing.T) {
	hostile := `x" onload="alert(2)`
	out := render(t, Config{Path: hostile})
	// No real double-quote may survive, so the payload cannot break out of the
	// data-api-base attribute into a new onload handler.
	if strings.Contains(out, `" onload=`) {
		t.Errorf("attribute breakout not neutralized:\n%s", out)
	}
	// The quotes must be escaped to &#34; inside the attribute value, leaving the
	// whole payload as one escaped data-api-base value.
	if !strings.Contains(out, `data-api-base="x&#34; onload=&#34;alert(2)api.php"`) {
		t.Errorf("quotes must be escaped inside the data-api-base value:\n%s", out)
	}
}

// render: determinism / no external state --------------------------------------

func TestRenderDeterministic(t *testing.T) {
	a := render(t, Config{Path: "/sub/"})
	b := render(t, Config{Path: "/sub/"})
	if a != b {
		t.Fatalf("Render is not deterministic across equal-input calls")
	}
}
