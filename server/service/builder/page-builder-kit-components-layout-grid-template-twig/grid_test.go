package grid

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_variant_enum", testValidate)
	t.Run("normalize_default_chain", testNormalize)
	t.Run("render_positive_auto", testRenderAuto)
	t.Run("render_positive_rankmods", testRenderRankmods)
	t.Run("render_positive_custom_min", testRenderCustomMin)
	t.Run("render_positive_block_path_preview", testRenderBlockPathPreview)
	t.Run("render_negative_unknown_variant_falls_to_auto", testRenderUnknownVariant)
	t.Run("render_negative_empty_children", testRenderEmptyChildren)
	t.Run("render_negative_nil_block_renderer", testRenderNilBlock)
	t.Run("render_negative_escapes_hostile_min", testRenderEscapeMin)
}

// render executes Render with cfg, failing the test on any error.
func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// blockRenderer returns a deterministic block dispatcher that prints the child,
// the computed pb_path and the preview flag — the shared block.twig equivalent
// for tests.
func blockRenderer() BlockRenderer {
	return func(w io.Writer, child Item, path string, preview bool) error {
		_, err := fmt.Fprintf(w, `<div class="pb-block" data-path="%s" data-preview="%v">%v</div>`, path, preview, child)
		return err
	}
}

// baseConfig returns a Config for the auto variant with three children and a
// pb_path of "/page".
func baseConfig() Config {
	cfg := DefaultConfig()
	cfg.Children = []Item{"a", "b", "c"}
	cfg.PbPath = "/page"
	cfg.Block = blockRenderer()
	return cfg
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 2 {
		t.Fatalf("Schema() = %d entries, want 2", len(s))
	}
	checks := []struct {
		name, typ, trait string
		def              any
		values           []string
	}{
		{"variant", "enum", "grid_variant", VariantAuto, VariantValues},
		{"min", "string", "grid_min", DefaultMin, nil},
	}
	for _, c := range checks {
		e, ok := s[c.name]
		if !ok {
			t.Fatalf("Schema() missing prop %q", c.name)
		}
		if e.Type != c.typ {
			t.Errorf("props.%s.type = %q, want %q", c.name, e.Type, c.typ)
		}
		if e.Trait != c.trait {
			t.Errorf("props.%s.trait = %q, want %q", c.name, e.Trait, c.trait)
		}
		if e.Default != c.def {
			t.Errorf("props.%s.default = %v, want %v", c.name, e.Default, c.def)
		}
		if len(e.Values) != len(c.values) {
			t.Fatalf("props.%s.values = %v, want %v", c.name, e.Values, c.values)
		}
		for i := range e.Values {
			if e.Values[i] != c.values[i] {
				t.Errorf("props.%s.values[%d] = %q, want %q", c.name, i, e.Values[i], c.values[i])
			}
		}
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "grid" {
		t.Fatalf("ID = %q, want grid", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_grid" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_grid", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "grid" {
		t.Fatalf("category/kind = %q/%q, want layout/grid", m.Category, m.Kind)
	}
	// No "palette" key in component.json → palette defaults to true
	// (PageBuilderKitCatalog.php:225 `!isset($meta['palette']) || $meta['palette'] !== false`).
	if !m.Palette {
		t.Fatalf("palette = %v, want true (absent palette key defaults to true)", m.Palette)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want []", m.PeerStyles)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 2 {
		t.Fatalf("meta props = %d, want 2", len(m.Props))
	}
	if len(m.Context.PageTypes) != 3 {
		t.Fatalf("pageTypes = %v, want [home list detail]", m.Context.PageTypes)
	}
	for i, want := range []string{"home", "list", "detail"} {
		if m.Context.PageTypes[i] != want {
			t.Errorf("pageTypes[%d] = %q, want %q", i, m.Context.PageTypes[i], want)
		}
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Variant != VariantAuto || p.Min != DefaultMin {
		t.Fatalf("DefaultProps() = %+v, want {auto 280px}", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	for _, v := range VariantValues {
		if err := (Props{Variant: v, Min: DefaultMin}).Validate(); err != nil {
			t.Errorf("Props{variant:%q}.Validate() = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"", "bogus", "Rankmods", "auto,rankmods", " rankmods "} {
		if err := (Props{Variant: v, Min: DefaultMin}).Validate(); err == nil {
			t.Errorf("Props{variant:%q}.Validate() = nil, want error", v)
		}
	}
}

func testNormalize(t *testing.T) {
	cases := []struct {
		in   Props
		want Props
	}{
		{Props{}, Props{Variant: VariantAuto, Min: DefaultMin}},
		{Props{Variant: "", Min: ""}, Props{Variant: VariantAuto, Min: DefaultMin}},
		{Props{Variant: VariantRankmods, Min: "320px"}, Props{Variant: VariantRankmods, Min: "320px"}},
		// unknown variant is kept verbatim (render falls through to auto branch).
		{Props{Variant: "bogus", Min: ""}, Props{Variant: "bogus", Min: DefaultMin}},
		// whitespace-only values are not "empty" in Twig |default semantics.
		{Props{Variant: " ", Min: " "}, Props{Variant: " ", Min: " "}},
	}
	for i, c := range cases {
		if got := NormalizeProps(c.in); got != c.want {
			t.Errorf("case %d: NormalizeProps(%+v) = %+v, want %+v", i, c.in, got, c.want)
		}
	}
}

func testRenderAuto(t *testing.T) {
	out := render(t, baseConfig())

	if !strings.Contains(out, `<div class="pb-grid--auto" style="--pb-grid-min: 280px;">`) {
		t.Errorf("auto wrapper missing:\n%s", out)
	}
	for _, child := range []string{"a", "b", "c"} {
		if !strings.Contains(out, fmt.Sprintf(">%v</div>", child)) {
			t.Errorf("auto output missing child %q:\n%s", child, out)
		}
	}
	// auto branch does NOT wrap children in rankmods items.
	if strings.Contains(out, "bili-rankmods") || strings.Contains(out, "pb-grid--rankmods") {
		t.Errorf("auto variant must not render rankmods markup:\n%s", out)
	}
}

func testRenderRankmods(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Variant = VariantRankmods
	out := render(t, cfg)

	if !strings.Contains(out, `<div class="bili-rankmods pb-grid--rankmods" style="--pb-grid-min: 280px;">`) {
		t.Errorf("rankmods wrapper missing:\n%s", out)
	}
	if got := strings.Count(out, `<div class="bili-rankmods__item">`); got != 3 {
		t.Errorf("rankmods item wrappers = %d, want 3:\n%s", got, out)
	}
	for _, child := range []string{"a", "b", "c"} {
		if !strings.Contains(out, fmt.Sprintf(">%v</div>", child)) {
			t.Errorf("rankmods output missing child %q:\n%s", child, out)
		}
	}
	// The auto class must not appear in the rankmods branch.
	if strings.Contains(out, "pb-grid--auto") {
		t.Errorf("rankmods variant must not render the auto class:\n%s", out)
	}
}

func testRenderCustomMin(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Min = "16rem"
	out := render(t, cfg)
	if !strings.Contains(out, `<div class="pb-grid--auto" style="--pb-grid-min: 16rem;">`) {
		t.Errorf("custom min not preserved:\n%s", out)
	}
}

func testRenderBlockPathPreview(t *testing.T) {
	cfg := baseConfig()
	cfg.Preview = true
	cfg.PbPath = "/blocks/home"
	out := render(t, cfg)

	// child paths mirror pb_path ~ '/children/' ~ j and the preview flag is
	// forwarded to the block dispatcher.
	for j, wantPath := range []string{"/blocks/home/children/0", "/blocks/home/children/1", "/blocks/home/children/2"} {
		if !strings.Contains(out, fmt.Sprintf(`data-path="%s"`, wantPath)) {
			t.Errorf("child %d path missing %q:\n%s", j, wantPath, out)
		}
	}
	if !strings.Contains(out, `data-preview="true"`) {
		t.Errorf("preview flag not forwarded:\n%s", out)
	}
}

func testRenderUnknownVariant(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Variant = "bogus"
	out := render(t, cfg)

	// An unknown variant falls through to the auto branch (the Twig
	// `{% if variant == 'rankmods' %}` test only matches the exact value).
	if !strings.Contains(out, `<div class="pb-grid--auto"`) {
		t.Errorf("unknown variant must fall back to the auto branch:\n%s", out)
	}
	if strings.Contains(out, "bili-rankmods") {
		t.Errorf("unknown variant must not render rankmods markup:\n%s", out)
	}
}

func testRenderEmptyChildren(t *testing.T) {
	cfg := DefaultConfig()
	out := render(t, cfg)

	// The wrapper renders even with no children (no `{% if children %}` guard
	// in the v11 template).
	if !strings.Contains(out, `<div class="pb-grid--auto" style="--pb-grid-min: 280px;">`) {
		t.Errorf("empty children must still render the wrapper:\n%s", out)
	}
	if strings.Contains(out, "bili-rankmods__item") {
		t.Errorf("empty children must not render any item wrapper:\n%s", out)
	}
}

func testRenderNilBlock(t *testing.T) {
	cfg := baseConfig()
	cfg.Block = nil
	out := render(t, cfg)

	// A nil dispatcher renders empty slots (like a slot with no child), but the
	// wrapper is still emitted.
	if !strings.Contains(out, `<div class="pb-grid--auto"`) {
		t.Errorf("nil block renderer must still emit the wrapper:\n%s", out)
	}
	if strings.Contains(out, "pb-block") {
		t.Errorf("nil block renderer must not render any child HTML:\n%s", out)
	}
}

func testRenderEscapeMin(t *testing.T) {
	cfg := baseConfig()
	cfg.Children = nil
	cfg.Block = nil
	cfg.Props.Min = `280px"></div><script>alert(1)</script><div class="x`
	out := render(t, cfg)

	// html/template must neutralize the hostile min so it cannot break out of
	// the style attribute and inject a <script> element.
	if strings.Contains(out, "<script") {
		t.Errorf("hostile min injected a <script>:\n%s", out)
	}
	if strings.Contains(out, `280px"></div>`) {
		t.Errorf("hostile min broke out of the style attribute:\n%s", out)
	}
	// The wrapper class and the (escaped) CSS property are still present.
	if !strings.Contains(out, `class="pb-grid--auto"`) {
		t.Errorf("wrapper missing after escaping:\n%s", out)
	}
}
