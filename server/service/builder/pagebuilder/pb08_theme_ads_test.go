package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	themeads "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-theme_ads-template-twig"
)

// TestPB08 is the PB08 entry: it locks the theme_ads component wiring — the
// page-tree -> typed-props -> HTML chain through the themeads slot dispatcher
// — under stable sub-test names so `go test -run '^TestPB08$'` selects every
// case instead of matching zero tests.
func TestPB08(t *testing.T) {
	t.Run("slot_all_renders_code", testThemeAdsSlotAll)
	t.Run("empty_and_unknown_slot_render_nothing", testThemeAdsEmptyUnknown)
	t.Run("visibility_gating", testThemeAdsVisibilityGating)
	t.Run("icon1_grid_and_marquee", testThemeAdsIcon1)
	t.Run("banner1_rows", testThemeAdsBanner1)
	t.Run("escaping_javascript_href", testThemeAdsEscaping)
	t.Run("preset_seed_renders_theme_ads", testThemeAdsPresetSeed)
	t.Run("sanitizer_preserves_theme_ads", testThemeAdsSanitizerPreserves)
}

func renderThemeAdsBlock(t *testing.T, block map[string]any, rt ThemeAdsRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderThemeAds(&buf, block, rt); err != nil {
		t.Fatalf("RenderThemeAds: %v", err)
	}
	return buf.String()
}

func testThemeAdsSlotAll(t *testing.T) {
	rt := ThemeAdsRuntime{
		Visible: true,
		Ads: themeads.Ads{
			All: themeads.CodeSlot{Btn: true, Content: `<div class="ad">x</div>`},
		},
	}
	out := renderThemeAdsBlock(t, map[string]any{
		"component": "theme_ads",
		"props":     map[string]any{"slot": "all"},
	}, rt)
	for _, want := range []string{
		`data-component="theme_ads" data-slot="all"`,
		`<div class="ads ads_w"><div class="ad">x</div></div>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("slot=all render missing %q\nfull: %s", want, out)
		}
	}
}

func testThemeAdsEmptyUnknown(t *testing.T) {
	rt := ThemeAdsRuntime{Visible: true, Ads: themeads.Ads{All: themeads.CodeSlot{Btn: true, Content: "x"}}}
	// empty slot (component.json default) renders nothing.
	if out := renderThemeAdsBlock(t, map[string]any{"component": "theme_ads"}, rt); out != "" {
		t.Fatalf("empty slot must render nothing, got %q", out)
	}
	// unknown slot renders nothing.
	if out := renderThemeAdsBlock(t, map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "nope"}}, rt); out != "" {
		t.Fatalf("unknown slot must render nothing, got %q", out)
	}
}

func testThemeAdsVisibilityGating(t *testing.T) {
	ads := themeads.Ads{All: themeads.CodeSlot{Btn: true, Content: "x"}}
	block := map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "all"}}

	// visible=false -> nothing.
	if out := renderThemeAdsBlock(t, block, ThemeAdsRuntime{Visible: false, Ads: ads}); out != "" {
		t.Fatalf("visible=false must render nothing, got %q", out)
	}
	// group btn=false -> nothing.
	if out := renderThemeAdsBlock(t, block, ThemeAdsRuntime{Visible: true, Ads: themeads.Ads{All: themeads.CodeSlot{Btn: false, Content: "x"}}}); out != "" {
		t.Fatalf("btn=false must render nothing, got %q", out)
	}
}

func testThemeAdsIcon1(t *testing.T) {
	rows := []themeads.SlotRow{
		{URL: "https://a.example.com/", Image: "https://a.example.com/i.jpg", Text: "甲"},
		{URL: "https://b.example.com/", Image: "https://b.example.com/i.jpg", Text: "乙"},
	}
	rt := ThemeAdsRuntime{Visible: true, Slots: themeads.Slots{Icon1: rows}}

	// grid (default variant, no marquee).
	out := renderThemeAdsBlock(t, map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "icon1"}}, rt)
	if !strings.Contains(out, `class="ads_icon1_grid`) {
		t.Fatalf("icon1 default must render the grid: %s", out)
	}
	if !strings.Contains(out, `data-slot="icon1"`) {
		t.Fatalf("icon1 grid missing data-slot: %s", out)
	}

	// marquee.
	out = renderThemeAdsBlock(t, map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "icon1", "marquee": true}}, rt)
	if !strings.Contains(out, `class="ads_icon1-marquee`) {
		t.Fatalf("icon1 marquee=true must render the marquee: %s", out)
	}
	// the marquee emits two copies (the second aria-hidden).
	if strings.Count(out, `ads_icon1-marquee-group`) != 2 {
		t.Fatalf("marquee must emit two groups, got %d", strings.Count(out, `ads_icon1-marquee-group`))
	}
	if !strings.Contains(out, `aria-hidden="true"`) {
		t.Fatal("marquee second group must carry aria-hidden")
	}
}

func testThemeAdsBanner1(t *testing.T) {
	rt := ThemeAdsRuntime{
		Visible: true,
		Slots: themeads.Slots{
			Banner1: []themeads.SlotRow{{URL: "https://a.example.com/", Image: "https://a.example.com/b.jpg", Note: "广告"}},
		},
	}
	out := renderThemeAdsBlock(t, map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "banner1"}}, rt)
	for _, want := range []string{
		`data-component="theme_ads" data-slot="banner1"`,
		`class="pb-theme-ads-banner1__link"`,
		`href="https://a.example.com/"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("banner1 render missing %q\nfull: %s", want, out)
		}
	}
}

func testThemeAdsEscaping(t *testing.T) {
	// a javascript: href on a banner1 row is neutralized.
	rt := ThemeAdsRuntime{
		Visible: true,
		Slots: themeads.Slots{
			Banner1: []themeads.SlotRow{{URL: "javascript:alert(1)", Image: "https://a.example.com/b.jpg", Note: "广告"}},
		},
	}
	out := renderThemeAdsBlock(t, map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "banner1"}}, rt)
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("javascript: href must be neutralized: %s", out)
	}
}

func testThemeAdsPresetSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindThemeAdsBlock(seed, "icon1")
	if block == nil {
		t.Fatal("preset-clean seed has no theme_ads slot=icon1 block")
	}
	rt := ThemeAdsRuntime{
		Visible: true,
		Slots: themeads.Slots{
			Icon1: []themeads.SlotRow{{URL: "https://a.example.com/", Image: "https://a.example.com/i.jpg", Text: "甲"}},
		},
	}
	out := renderThemeAdsBlock(t, block, rt)
	if !strings.Contains(out, `data-slot="icon1"`) {
		t.Fatalf("preset seed theme_ads(icon1) render missing data-slot: %s", out)
	}
}

func testThemeAdsSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "theme_ads", "props": {"slot": "all", "marquee": false}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	blocks := regionBlocksOf(asPage(out), "content")
	if len(blocks) != 1 {
		t.Fatalf("content blocks = %d, want 1 (theme_ads preserved)", len(blocks))
	}
	b, _ := blocks[0].(map[string]any)
	if b["component"] != "theme_ads" {
		t.Fatalf("component = %v, want theme_ads", b["component"])
	}
	props, _ := b["props"].(map[string]any)
	if props["slot"] != "all" {
		t.Fatalf("sanitized slot = %v, want all", props["slot"])
	}
}
