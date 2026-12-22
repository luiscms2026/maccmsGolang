package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	adsgrid "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-ads_grid-template-twig"
)

// TestPB10 is the PB10 entry: it locks the ads_grid component wiring — the
// page-tree -> typed-props -> HTML chain through the adsgrid component —
// under stable sub-test names so `go test -run '^TestPB10$'` selects every
// case instead of matching zero tests.
func TestPB10(t *testing.T) {
	t.Run("np2_seed_renders_splash_grid", testAdsGridNp2Seed)
	t.Run("props_defaults_and_unset_items", testAdsGridDefaults)
	t.Run("props_custom_items_and_routes", testAdsGridCustom)
	t.Run("explicit_empty_items_render_nothing", testAdsGridExplicitEmpty)
	t.Run("illegal_items_shape_rejected", testAdsGridIllegalShape)
	t.Run("escaping_href_and_label", testAdsGridEscaping)
	t.Run("page_without_ads_grid_is_noop", testAdsGridNoBlock)
}

func renderAdsGridBlock(t *testing.T, block map[string]any, rt AdsGridRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderAdsGrid(&buf, block, rt); err != nil {
		t.Fatalf("RenderAdsGrid: %v", err)
	}
	return buf.String()
}

func testAdsGridNp2Seed(t *testing.T) {
	seed, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 homepage seed missing")
	}
	block := FindAdsGridBlock(seed)
	if block == nil {
		t.Fatal("preset-np2 seed has no ads_grid block in content region")
	}

	out := renderAdsGridBlock(t, block, AdsGridRuntime{})
	for _, want := range []string{
		`class="pb-ads-grid pb-ads-grid--splash np2-ads"`,
		`data-component="ads_grid"`,
		`class="pb-ads-grid__item"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("np2 seed render missing %q\nfull: %s", want, out)
		}
	}

	// the full page-tree entry renders the same block.
	var buf bytes.Buffer
	found, err := RenderAdsGridPage(&buf, seed, AdsGridRuntime{})
	if err != nil || !found {
		t.Fatalf("RenderAdsGridPage = (%v, %v), want (true, nil)", found, err)
	}
	if buf.String() != out {
		t.Fatalf("RenderAdsGridPage output differs from RenderAdsGrid")
	}
}

func testAdsGridDefaults(t *testing.T) {
	// An empty block (no props) falls back to the ten example slots (variant
	// default, nil items -> ExampleItems). Provide a LangKnown resolver so the
	// built-in example slots emit their data-lang keys.
	rt := AdsGridRuntime{Resolvers: &adsgrid.Resolvers{LangKnown: func(label, lang string) bool { return true }}}
	out := renderAdsGridBlock(t, map[string]any{"component": "ads_grid"}, rt)
	if !strings.Contains(out, `class="pb-ads-grid"`) {
		t.Fatalf("defaults: missing grid wrapper: %s", out)
	}
	// ten example slots, no cover -> colour tiles only, labels present.
	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 10 {
		t.Fatalf("defaults: expected 10 example items, got %d", got)
	}
	if !strings.Contains(out, "会员福利") {
		t.Fatal("defaults: missing example label 会员福利")
	}
	// example slots carry data-lang (built-in lang keys).
	if !strings.Contains(out, `data-lang="pb_ad_vip"`) {
		t.Fatal("defaults: example slot missing data-lang key")
	}
}

func testAdsGridCustom(t *testing.T) {
	block := map[string]any{
		"component": "ads_grid",
		"props": map[string]any{
			"variant": "default",
			"items": []any{
				map[string]any{"id": "ad_vip", "label": "会员福利", "href": "", "cover": "/upload/a.jpg"},
				map[string]any{"id": "ad_rank", "label": "排行榜", "href": "", "cover": ""},
			},
		},
	}
	out := renderAdsGridBlock(t, block, AdsGridRuntime{})
	// ad_vip -> user/index, ad_rank -> label/rank (route-by-id fallback).
	for _, want := range []string{
		`href="user/index"`,
		`href="label/rank"`,
		`src="/upload/a.jpg"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("custom items: missing %q\nfull: %s", want, out)
		}
	}
}

func testAdsGridExplicitEmpty(t *testing.T) {
	// An explicit empty items array renders nothing (non-splash).
	block := map[string]any{
		"component": "ads_grid",
		"props":     map[string]any{"variant": "default", "items": []any{}},
	}
	if out := renderAdsGridBlock(t, block, AdsGridRuntime{}); out != "" {
		t.Fatalf("explicit empty items must render nothing, got %q", out)
	}
}

func testAdsGridIllegalShape(t *testing.T) {
	block := map[string]any{
		"component": "ads_grid",
		"props":     map[string]any{"items": "not-an-array"},
	}
	var buf bytes.Buffer
	if err := RenderAdsGrid(&buf, block, AdsGridRuntime{}); err == nil {
		t.Fatal("non-array items must error")
	}
	if buf.Len() != 0 {
		t.Fatalf("non-array items wrote output before error: %q", buf.String())
	}
}

func testAdsGridEscaping(t *testing.T) {
	// A javascript: href is neutralized and a hostile label is escaped.
	block := map[string]any{
		"component": "ads_grid",
		"props": map[string]any{
			"variant": "default",
			"items": []any{
				map[string]any{"id": "x", "label": `<script>alert(1)</script>`, "href": "javascript:alert(1)", "cover": ""},
			},
		},
	}
	out := renderAdsGridBlock(t, block, AdsGridRuntime{})
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
	if strings.Contains(out, "<script>") {
		t.Fatal("label must be HTML-escaped")
	}
}

func testAdsGridNoBlock(t *testing.T) {
	// preset-clean homepage has no ads_grid block.
	clean, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean seed missing")
	}
	if FindAdsGridBlock(clean) != nil {
		t.Fatal("preset-clean seed must have no ads_grid block")
	}
	var buf bytes.Buffer
	found, err := RenderAdsGridPage(&buf, clean, AdsGridRuntime{})
	if err != nil {
		t.Fatalf("RenderAdsGridPage(clean) = error %v", err)
	}
	if found {
		t.Fatal("RenderAdsGridPage(clean) must report found=false")
	}
	if buf.Len() != 0 {
		t.Fatalf("RenderAdsGridPage(clean) wrote %d bytes, want 0", buf.Len())
	}
}
