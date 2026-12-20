package usernotifypanel

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_empty", testSchemaEmpty)
	t.Run("component_meta", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_no_constraints", testValidate)
	t.Run("props_json_contract", testPropsJSON)
	t.Run("render_root", testRenderRoot)
	t.Run("render_tabs", testRenderTabs)
	t.Run("render_single_active_tab", testRenderSingleActiveTab)
	t.Run("render_mark_all", testRenderMarkAll)
	t.Run("render_loading_and_pager", testRenderLoadingAndPager)
	t.Run("render_empty_list", testRenderEmptyList)
	t.Run("render_empty_state", testRenderEmptyState)
	t.Run("render_svg_well_formed", testRenderSVGWellFormed)
	t.Run("render_no_inline_assets", testRenderNoInlineAssets)
	t.Run("render_no_template_artifacts", testRenderNoTemplateArtifacts)
	t.Run("render_deterministic", testRenderDeterministic)
}

func renderString(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func testSchemaEmpty(t *testing.T) {
	// user_notify_panel declares "props": {} in component.json — empty schema.
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema() = %d entries, want 0 (empty props)", len(s))
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "user_notify_panel" {
		t.Fatalf("ID = %q, want user_notify_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_notify_panel" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_user_notify_panel", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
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
	if len(m.PageTypes) != 1 || m.PageTypes[0] != "member" {
		t.Fatalf("page_types = %v, want [member]", m.PageTypes)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Requires)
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

func testRenderRoot(t *testing.T) {
	out := renderString(t)
	for _, want := range []string{
		`<div class="pb-notify" data-component="user_notify_panel">`,
		`<div class="co-right" data-mac-notify-page data-notify-collapse-chars="80">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
}

func testRenderTabs(t *testing.T) {
	out := renderString(t)
	// The seven v11 tabs, in order, with their data-notify-type values and
	// zh labels.
	wantTabs := []struct{ typ, label string }{
		{"", "全部"},
		{"announce", "公告"},
		{"system", "系统"},
		{"order", "订单"},
		{"vip", "VIP"},
		{"activity", "活动"},
		{"reply", "回复"},
	}
	for _, tab := range wantTabs {
		frag := `data-notify-type="` + tab.typ + `"`
		if !strings.Contains(out, frag) {
			t.Fatalf("tab data-notify-type=%q missing:\n%s", tab.typ, out)
		}
		if !strings.Contains(out, ">"+tab.label+"</a>") {
			t.Fatalf("tab label %q missing:\n%s", tab.label, out)
		}
	}
	if strings.Count(out, `role="tab"`) != 7 {
		t.Fatalf("role=tab count = %d, want 7", strings.Count(out, `role="tab"`))
	}
}

func testRenderSingleActiveTab(t *testing.T) {
	out := renderString(t)
	if strings.Count(out, `aria-selected="true"`) != 1 {
		t.Fatalf("aria-selected=true count = %d, want exactly 1 (全部 only)",
			strings.Count(out, `aria-selected="true"`))
	}
	// Only the first tab (empty data-notify-type) is active.
	if !strings.Contains(out, `class="is-active" data-notify-type="" data-lang="string_all" role="tab" aria-selected="true">全部</a>`) {
		t.Fatalf("the 全部 tab must be the single active tab:\n%s", out)
	}
	if strings.Count(out, `aria-selected="false"`) != 6 {
		t.Fatalf("aria-selected=false count = %d, want 6", strings.Count(out, `aria-selected="false"`))
	}
}

func testRenderMarkAll(t *testing.T) {
	out := renderString(t)
	if !strings.Contains(out, `id="js-notify-mark-all" class="mac-notify-mark-all" data-lang="notify_mark_all_read">全部已读</a>`) {
		t.Fatalf("mark-all link missing or malformed:\n%s", out)
	}
}

func testRenderLoadingAndPager(t *testing.T) {
	out := renderString(t)
	if !strings.Contains(out, `<p id="js-notify-loading" class="mac-notify-loading" hidden data-lang="string_topic_feed_loading">加载中…</p>`) {
		t.Fatalf("loading placeholder missing or malformed:\n%s", out)
	}
	if !strings.Contains(out, `<div id="js-notify-pager" class="mac-notify-pager" hidden></div>`) {
		t.Fatalf("pager placeholder missing or malformed:\n%s", out)
	}
}

func testRenderEmptyList(t *testing.T) {
	out := renderString(t)
	// The <ul> must be server-side empty: rows are hydrated client-side.
	idx := strings.Index(out, `<ul id="js-notify-list"`)
	if idx < 0 {
		t.Fatalf("notify list <ul> missing:\n%s", out)
	}
	if !strings.Contains(out, `<ul id="js-notify-list" class="mac-notify-list" role="list"></ul>`) {
		t.Fatalf("notify list <ul> must be empty (data-inert shell):\n%s", out)
	}
}

func testRenderEmptyState(t *testing.T) {
	out := renderString(t)
	if !strings.Contains(out, `id="js-notify-empty" class="mac-notify-empty pb-empty-state" hidden role="status"`) {
		t.Fatalf("empty state wrapper missing or malformed:\n%s", out)
	}
	if !strings.Contains(out, `class="pb-empty-state__title" data-lang="notify_empty">暂无消息</p>`) {
		t.Fatalf("empty state title missing or malformed:\n%s", out)
	}
	// The empty state is hidden initially (hydration toggles it).
	if !strings.Contains(out, `id="js-notify-empty"`) {
		t.Fatalf("empty state id missing:\n%s", out)
	}
}

// ---- render/SVG hygiene ----------------------------------------------------

func testRenderSVGWellFormed(t *testing.T) {
	out := renderString(t)
	svgStart := strings.Index(out, "<svg class=\"pb-empty-state__svg\"")
	if svgStart < 0 {
		t.Fatalf("empty-state SVG missing:\n%s", out)
	}
	svgEnd := strings.Index(out[svgStart:], "</svg>")
	if svgEnd < 0 {
		t.Fatalf("empty-state SVG not closed:\n%s", out)
	}
	svg := out[svgStart : svgStart+svgEnd+len("</svg>")]

	dec := xml.NewDecoder(strings.NewReader(svg))
	var (
		svgCount int
		children = map[string]int{}
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("empty-state SVG is not well-formed XML: %v", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "svg":
			svgCount++
		default:
			children[start.Name.Local]++
		}
	}
	if svgCount != 1 {
		t.Fatalf("svg root count = %d, want 1", svgCount)
	}
	// The v11 illustration is composed of these primitive shapes only.
	for _, el := range []string{"ellipse", "circle", "path", "rect"} {
		if children[el] == 0 {
			t.Fatalf("empty-state SVG missing <%s> child (v11 illustration)", el)
		}
	}
	// The color-mix accent theming is what makes the art "themeable".
	if !strings.Contains(svg, "var(--c-accent)") {
		t.Fatalf("empty-state SVG must theme off --c-accent:\n%s", svg)
	}
}

// testRenderNoInlineAssets is the v11 asset-boundary negative: the template
// declares style.css / script.js in component.json assets but inlines neither
// (the page shell loads both out-of-band), so the markup must not carry a
// <script> or <link> tag.
func testRenderNoInlineAssets(t *testing.T) {
	out := renderString(t)
	for _, forbidden := range []string{"<script", "<link", "rel=\"stylesheet\""} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("template must not inline assets (found %q):\n%s", forbidden, out)
		}
	}
}

// testRenderNoTemplateArtifacts asserts no Twig/PHP residue survives in the
// Go-native output, and no dynamic Twig expression/comment marker remains.
func testRenderNoTemplateArtifacts(t *testing.T) {
	out := renderString(t)
	for _, forbidden := range []string{"{%", "{{", "{#", "#}", "<?", "<?php", "maccms.path", "mac_url("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q:\n%s", forbidden, out)
		}
	}
}

func testRenderDeterministic(t *testing.T) {
	first := renderString(t)
	for i := 0; i < 3; i++ {
		if got := renderString(t); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}
