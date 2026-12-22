package pagebuilder

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

// TestPB06 is the PB06 entry: it locks the header_decor component wiring — the
// preset/page-tree -> typed-props -> HTML chain through the headerdecor
// component — under stable sub-test names so `go test -run '^TestPB06$'`
// selects every case instead of matching zero tests.
func TestPB06(t *testing.T) {
	t.Run("preset_seed_renders_header_decor", testHeaderDecorPresetSeed)
	t.Run("props_defaults_match_component_json", testHeaderDecorDefaults)
	t.Run("props_bounded_width", testHeaderDecorBoundedWidth)
	t.Run("height_clamp_and_zero", testHeaderDecorHeightClamp)
	t.Run("image_background", testHeaderDecorImage)
	t.Run("banner1_host", testHeaderDecorBanner1)
	t.Run("coerce_and_escape", testHeaderDecorCoerceEscape)
	t.Run("page_without_header_decor_is_noop", testHeaderDecorNoBlock)
}

func renderHeaderDecorBlock(t *testing.T, block map[string]any, rt HeaderDecorRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderHeaderDecor(&buf, block, rt); err != nil {
		t.Fatalf("RenderHeaderDecor: %v", err)
	}
	return buf.String()
}

func testHeaderDecorPresetSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindHeaderDecorBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no header_decor block in hero region")
	}

	out := renderHeaderDecorBlock(t, block, HeaderDecorRuntime{})
	for _, want := range []string{
		`<div class="pb-header-decor pb-header-decor--full"`,
		`height: 72px; min-height: 72px;`,
		`role="presentation" aria-hidden="true"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset seed render missing %q\nfull: %s", want, out)
		}
	}
	// seed props width=100% -> full, no explicit width in the style.
	if strings.Contains(out, "width:") {
		t.Fatal("full-width decor must not emit an explicit width")
	}

	// the full page-tree entry renders the same block.
	var buf bytes.Buffer
	found, err := RenderHeaderDecorPage(&buf, seed, HeaderDecorRuntime{})
	if err != nil || !found {
		t.Fatalf("RenderHeaderDecorPage = (%v, %v), want (true, nil)", found, err)
	}
	if buf.String() != out {
		t.Fatalf("RenderHeaderDecorPage output differs from RenderHeaderDecor")
	}
}

func testHeaderDecorDefaults(t *testing.T) {
	// An empty block (no props) falls back to width 100% / height 72 / no image.
	out := renderHeaderDecorBlock(t, map[string]any{"component": "header_decor"}, HeaderDecorRuntime{})
	if !strings.Contains(out, `pb-header-decor pb-header-decor--full`) {
		t.Fatal("defaults: missing full-width modifier")
	}
	if !strings.Contains(out, `height: 72px; min-height: 72px;`) {
		t.Fatal("defaults: missing default height 72px")
	}
	if strings.Contains(out, "pb-header-decor--image") {
		t.Fatal("defaults: must not render the image modifier")
	}
}

func testHeaderDecorBoundedWidth(t *testing.T) {
	block := map[string]any{"component": "header_decor", "props": map[string]any{"width": "60%"}}
	out := renderHeaderDecorBlock(t, block, HeaderDecorRuntime{})
	if !strings.Contains(out, `width: 60%;`) {
		t.Fatalf("bounded width missing in style: %s", out)
	}
	if strings.Contains(out, "pb-header-decor--full") {
		t.Fatal("bounded width must not carry the --full modifier")
	}
}

func testHeaderDecorHeightClamp(t *testing.T) {
	// height 999 clamps to 800px.
	out := renderHeaderDecorBlock(t, map[string]any{"component": "header_decor", "props": map[string]any{"height": 999}}, HeaderDecorRuntime{})
	if !strings.Contains(out, `height: 800px; min-height: 800px;`) {
		t.Fatalf("height 999 must clamp to 800px: %s", out)
	}

	// height 0 with no image renders nothing (no placeholder).
	out = renderHeaderDecorBlock(t, map[string]any{"component": "header_decor", "props": map[string]any{"height": 0}}, HeaderDecorRuntime{})
	if strings.Contains(out, "pb-header-decor") {
		t.Fatalf("height 0 + no image must render nothing: %s", out)
	}
}

func testHeaderDecorImage(t *testing.T) {
	block := map[string]any{"component": "header_decor", "props": map[string]any{"image": "https://cdn.example.com/decor.jpg"}}
	out := renderHeaderDecorBlock(t, block, HeaderDecorRuntime{})
	if !strings.Contains(out, `pb-header-decor--image`) {
		t.Fatalf("image decor missing image modifier: %s", out)
	}
	if !strings.Contains(out, `background-image: url('https://cdn.example.com/decor.jpg')`) {
		t.Fatalf("image decor missing background-image: %s", out)
	}
}

func testHeaderDecorBanner1(t *testing.T) {
	// banner1 on + no image -> the banner1 host slot replaces the blank strip.
	rt := HeaderDecorRuntime{Banner1HTML: template.HTML(`<div class="ad">banner1</div>`)}
	out := renderHeaderDecorBlock(t, map[string]any{
		"component": "header_decor",
		"props":     map[string]any{"show_banner1": true},
	}, rt)
	if !strings.Contains(out, `pb-header-decor--banner1-host`) || !strings.Contains(out, `data-component="header_decor"`) {
		t.Fatalf("banner1 host slot missing: %s", out)
	}
	if !strings.Contains(out, `<div class="ad">banner1</div>`) {
		t.Fatalf("banner1 slot HTML not embedded: %s", out)
	}
	if strings.Contains(out, `role="presentation"`) {
		t.Fatal("banner1 host must not render the blank strip when there is no image")
	}

	// banner1 on + image -> the decor strip renders, followed by the banner1 host.
	out = renderHeaderDecorBlock(t, map[string]any{
		"component": "header_decor",
		"props":     map[string]any{"show_banner1": true, "image": "https://cdn.example.com/decor.jpg"},
	}, rt)
	if !strings.Contains(out, `pb-header-decor--image`) || !strings.Contains(out, `pb-header-decor--banner1-host`) {
		t.Fatalf("image + banner1 must render both the strip and the host: %s", out)
	}
}

func testHeaderDecorCoerceEscape(t *testing.T) {
	// an invalid width coerces to 100% (no explicit width, --full present).
	out := renderHeaderDecorBlock(t, map[string]any{"component": "header_decor", "props": map[string]any{"width": "evil"}}, HeaderDecorRuntime{})
	if !strings.Contains(out, "pb-header-decor--full") {
		t.Fatalf("invalid width must coerce to full: %s", out)
	}
	if strings.Contains(out, "width:") {
		t.Fatal("coerced full width must not emit an explicit width")
	}

	// a javascript: image URL is neutralized in CSS url() context.
	out = renderHeaderDecorBlock(t, map[string]any{"component": "header_decor", "props": map[string]any{"image": "javascript:alert(1)"}}, HeaderDecorRuntime{})
	if strings.Contains(out, "javascript:") {
		t.Fatalf("javascript: image URL must be neutralized: %s", out)
	}
}

func testHeaderDecorNoBlock(t *testing.T) {
	// np2 homepage has an empty hero region: no header_decor block.
	np2, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 seed missing")
	}
	if FindHeaderDecorBlock(np2) != nil {
		t.Fatal("preset-np2 seed must have no header_decor block")
	}
	var buf bytes.Buffer
	found, err := RenderHeaderDecorPage(&buf, np2, HeaderDecorRuntime{})
	if err != nil {
		t.Fatalf("RenderHeaderDecorPage(np2) = error %v", err)
	}
	if found {
		t.Fatal("RenderHeaderDecorPage(np2) must report found=false")
	}
	if buf.Len() != 0 {
		t.Fatalf("RenderHeaderDecorPage(np2) wrote %d bytes, want 0", buf.Len())
	}
}
