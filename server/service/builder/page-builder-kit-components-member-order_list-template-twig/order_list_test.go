package orderlist

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_empty", testSchema)
	t.Run("component_meta", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_no_constraints", testValidate)
	t.Run("render_positive_default", testRenderDefault)
	t.Run("render_positive_subdir_path", testRenderSubdirPath)
	t.Run("render_positive_path_tpl", testRenderPathTpl)
	t.Run("render_positive_empty_path_falls_back", testRenderEmptyPathFallback)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_negative_unsafe_scheme", testRenderUnsafeScheme)
	t.Run("render_deterministic", testRenderDeterministic)
	t.Run("render_no_template_artifacts", testRenderNoArtifacts)
	t.Run("props_json_contract", testPropsJSON)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func testSchema(t *testing.T) {
	s := Schema()
	// order_list declares "props": {} in component.json — an empty schema.
	if len(s) != 0 {
		t.Fatalf("Schema() = %d entries, want 0 (empty props)", len(s))
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "order_list" {
		t.Fatalf("ID = %q, want order_list", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_order_list" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_order_list", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want member/member/false", m.Category, m.Kind, m.Palette)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0 (empty props)", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	// no props, no constraints — every Props value is valid.
	if err := (Props{}).Validate(); err != nil {
		t.Fatalf("Props{}.Validate() = %v, want nil", err)
	}
}

func testPropsJSON(t *testing.T) {
	b, err := json.Marshal(Props{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != "{}" {
		t.Fatalf("Props{} marshal = %s, want {}", b)
	}
}

// ---- positive renders ------------------------------------------------------

func testRenderDefault(t *testing.T) {
	out := render(t, DefaultConfig())

	for _, want := range []string{
		`<div class="member-order-list mac-orders-wrap"`,
		`data-component="order_list"`,
		`data-mac-user-orders`,
		`data-api-base="/api.php"`,
		`<h2 class="member-card__title" data-lang="user_zxczjl">在线充值记录</h2>`,
		`<ul class="member-order-list__items order__list data__list mac-plog-list mac-orders-list"></ul>`,
		`<p class="mac-ulog-loading member-pay-muted" data-lang="string_loading">加载中~</p>`,
		`<div class="member-page"></div>`,
		// v11 `_tpl|default('')` + script path → bare relative src.
		`<script src="page-builder-components/order_list/script.js" defer></script>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default render missing %q:\n%s", want, out)
		}
	}
}

func testRenderSubdirPath(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Path = "/subdir/"
	out := render(t, cfg)
	// v11 `maccms.path|trim('/') ~ '/api.php'` → "subdir/api.php".
	if !strings.Contains(out, `data-api-base="subdir/api.php"`) {
		t.Errorf("subdir path must derive a relative api_base:\n%s", out)
	}
	if strings.Contains(out, `data-api-base="/api.php"`) {
		t.Errorf("subdir path must not produce the root api_base:\n%s", out)
	}
}

func testRenderPathTpl(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PathTpl = "/theme/default/"
	out := render(t, cfg)
	if !strings.Contains(out, `<script src="/theme/default/page-builder-components/order_list/script.js" defer></script>`) {
		t.Errorf("path_tpl override not applied to script src:\n%s", out)
	}
}

func testRenderEmptyPathFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Path = "" // v11 maccms.path is always "/"; empty falls back to "/".
	out := render(t, cfg)
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Errorf("empty path must fall back to the root api_base:\n%s", out)
	}
}

// ---- negative renders ------------------------------------------------------

func testRenderEscape(t *testing.T) {
	cfg := DefaultConfig()
	// Hostile path injected into data-api-base (HTML attribute context) and
	// hostile path_tpl injected into the script src (URL attribute context).
	cfg.Path = `"><img src=x onerror=alert(1)>`
	cfg.PathTpl = `"><script>alert(1)</script>`
	out := render(t, cfg)

	for _, forbidden := range []string{
		`<img src=x`,
		`<script>alert(1)`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("hostile input was not escaped: %q present in:\n%s", forbidden, out)
		}
	}
	// The attribute-breaking double quote is neutralised in the data-api-base
	// attribute (HTML attribute escaping produces &#34;).
	if !strings.Contains(out, "&#34;") {
		t.Errorf("expected quote escaping to &#34; in output:\n%s", out)
	}
}

func testRenderUnsafeScheme(t *testing.T) {
	cfg := DefaultConfig()
	// A javascript: prefix in the theme asset base must not survive into the
	// script src (html/template URL-context sanitisation).
	cfg.PathTpl = "javascript:alert(1)//"
	out := render(t, cfg)
	if strings.Contains(out, "javascript:") {
		t.Errorf("unsafe javascript: scheme emitted verbatim in script src:\n%s", out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func testRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func testRenderNoArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "maccms.path", "mac_url(", "api.php/"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
