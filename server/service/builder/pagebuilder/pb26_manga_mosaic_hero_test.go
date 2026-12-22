package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	mangamosaichero "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-manga_mosaic_hero-template-twig"
)

// TestPB26 is the PB26 entry: it locks the manga_mosaic_hero component wiring —
// the page-tree -> typed-props -> HTML chain through the mangamosaichero
// component — under stable sub-test names so `go test -run '^TestPB26$'`
// selects every case instead of matching zero tests.
func TestPB26(t *testing.T) {
	t.Run("scaffold_produces_block", testMosaicScaffold)
	t.Run("props_defaults_manga", testMosaicDefaults)
	t.Run("render_mosaic_cards", testMosaicRender)
	t.Run("empty_items_render_nothing", testMosaicEmpty)
	t.Run("nav_and_dots_over_six", testMosaicNav)
	t.Run("illegal_enum_rejected", testMosaicIllegal)
	t.Run("escaping_name_and_url", testMosaicEscaping)
	t.Run("sanitizer_preserves", testMosaicSanitizerPreserves)
}

func renderMosaicBlock(t *testing.T, block map[string]any, rt MangaMosaicHeroRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMangaMosaicHero(&buf, block, rt); err != nil {
		t.Fatalf("RenderMangaMosaicHero: %v", err)
	}
	return buf.String()
}

func mosaicItems(n int) []mangamosaichero.Item {
	items := make([]mangamosaichero.Item, n)
	for i := range items {
		items[i] = mangamosaichero.Item{
			Name:  "漫画" + string(rune('A'+i%26)),
			Pic:   "https://cdn.example.com/" + string(rune('a'+i%26)) + ".jpg",
			URL:   "/manga/" + string(rune('1'+i%9)),
			Class: "热血",
			Blurb: "简介",
		}
	}
	return items
}

func testMosaicScaffold(t *testing.T) {
	page := NewScaffolder().DefaultPageForRoute("manga/index", "preset-clean")
	block := FindMangaMosaicHeroBlock(page)
	if block == nil {
		t.Fatal("manga/index scaffold has no manga_mosaic_hero block")
	}
	out := renderMosaicBlock(t, block, MangaMosaicHeroRuntime{Items: mosaicItems(6)})
	if !strings.Contains(out, `data-component="manga_mosaic_hero"`) {
		t.Fatalf("scaffold render missing data-component: %s", out)
	}
}

func testMosaicDefaults(t *testing.T) {
	out := renderMosaicBlock(t, map[string]any{"component": "manga_mosaic_hero"}, MangaMosaicHeroRuntime{Items: mosaicItems(6)})
	if !strings.Contains(out, `class="mc-mosaic pb-manga-mosaic"`) {
		t.Fatalf("defaults: missing wrapper: %s", out)
	}
}

func testMosaicRender(t *testing.T) {
	out := renderMosaicBlock(t, map[string]any{"component": "manga_mosaic_hero"}, MangaMosaicHeroRuntime{Items: mosaicItems(6)})
	for _, want := range []string{
		`class="mc-mosaic__card mc-mosaic__card--tall"`, // first card is tall
		`class="mc-mosaic__group is-focus"`,             // first group is focus
		`href="/manga/1"`,
		`data-component="manga_mosaic_hero"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
}

func testMosaicEmpty(t *testing.T) {
	if out := renderMosaicBlock(t, map[string]any{"component": "manga_mosaic_hero"}, MangaMosaicHeroRuntime{}); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func testMosaicNav(t *testing.T) {
	// > 6 items -> prev/next nav + dots.
	out := renderMosaicBlock(t, map[string]any{"component": "manga_mosaic_hero"}, MangaMosaicHeroRuntime{Items: mosaicItems(12)})
	if !strings.Contains(out, `data-dir="-1"`) || !strings.Contains(out, `data-dir="1"`) {
		t.Fatalf(">6 items must render nav buttons: %s", out)
	}
	if !strings.Contains(out, `class="mc-mosaic__dot`) {
		t.Fatalf(">6 items must render dots: %s", out)
	}
	// <= 6 items -> no nav.
	out = renderMosaicBlock(t, map[string]any{"component": "manga_mosaic_hero"}, MangaMosaicHeroRuntime{Items: mosaicItems(6)})
	if strings.Contains(out, `data-dir="`) {
		t.Fatal("<=6 items must not render nav buttons")
	}
}

func testMosaicIllegal(t *testing.T) {
	for _, props := range []map[string]any{{"bind": "nope"}, {"by": "bad"}, {"num": 99}} {
		block := map[string]any{"component": "manga_mosaic_hero", "props": props}
		var buf bytes.Buffer
		if err := RenderMangaMosaicHero(&buf, block, MangaMosaicHeroRuntime{Items: mosaicItems(6)}); err == nil {
			t.Fatalf("RenderMangaMosaicHero(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderMangaMosaicHero(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}
}

func testMosaicEscaping(t *testing.T) {
	items := []mangamosaichero.Item{
		{Name: `<script>alert(1)</script>`, Pic: "javascript:alert(1)", URL: "javascript:alert(1)", Blurb: "<b>x</b>"},
	}
	out := renderMosaicBlock(t, map[string]any{"component": "manga_mosaic_hero"}, MangaMosaicHeroRuntime{Items: items})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testMosaicSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "manga/index",
		"regions": {
			"hero": [{"component": "manga_mosaic_hero", "props": {"bind": "manga", "type": 0, "num": 24, "by": "hits_week"}}]
		}
	}`)
	out := s.SanitizePbPage("manga/index", page)
	b := blockByComponent(asPage(out), "hero", "manga_mosaic_hero")
	if b == nil {
		t.Fatal("manga_mosaic_hero block dropped from hero")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "manga" || props["num"] != 24 || props["by"] != "hits_week" {
		t.Fatalf("sanitized props = %v, want bind manga num 24 by hits_week", props)
	}
}
