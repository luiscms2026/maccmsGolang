package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	carouselcompact "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-carousel-compact-template-twig"
)

// TestPB14 is the PB14 entry: it locks the carousel-compact component wiring —
// the page-tree -> typed-props -> HTML chain through the carouselcompact
// component — under stable sub-test names so `go test -run '^TestPB14$'`
// selects every case instead of matching zero tests.
func TestPB14(t *testing.T) {
	t.Run("props_defaults", testCarouselCompactDefaults)
	t.Run("props_custom", testCarouselCompactCustom)
	t.Run("render_slides", testCarouselCompactRender)
	t.Run("empty_items_render_nothing", testCarouselCompactEmpty)
	t.Run("bind_art_data_cover_kind", testCarouselCompactArt)
	t.Run("cover_orient", testCarouselCompactOrient)
	t.Run("escaping_name_and_url", testCarouselCompactEscaping)
	t.Run("sanitizer_preserves", testCarouselCompactSanitizerPreserves)
}

func renderCarouselCompactBlock(t *testing.T, block map[string]any, rt CarouselCompactRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderCarouselCompact(&buf, block, rt); err != nil {
		t.Fatalf("RenderCarouselCompact: %v", err)
	}
	return buf.String()
}

func carouselCompactItems() []carouselcompact.Item {
	return []carouselcompact.Item{
		{Name: "片一", Pic: "https://cdn.example.com/a.jpg", URL: "/vod/1", TypeID: 1},
		{Name: "片二", Pic: "https://cdn.example.com/b.jpg", URL: "/vod/2", TypeID: 2},
	}
}

func testCarouselCompactDefaults(t *testing.T) {
	// An empty block falls back to the component defaults via Normalize.
	out := renderCarouselCompactBlock(t, map[string]any{"component": "carousel-compact"}, CarouselCompactRuntime{Items: carouselCompactItems()})
	if !strings.Contains(out, `<section class="pb-ccc"`) {
		t.Fatalf("defaults: missing section: %s", out)
	}
	if strings.Contains(out, `data-cover-kind="book"`) {
		t.Fatal("defaults: bind=vod must not emit data-cover-kind=book")
	}
}

func testCarouselCompactCustom(t *testing.T) {
	block := map[string]any{
		"component": "carousel-compact",
		"props":     map[string]any{"bind": "manga", "by": "hits", "num": 3, "type": 2},
	}
	out := renderCarouselCompactBlock(t, block, CarouselCompactRuntime{Items: carouselCompactItems()})
	// manga -> every slide is vertical.
	if !strings.Contains(out, `data-cover-orient="v"`) {
		t.Fatalf("manga slides must be vertical: %s", out)
	}
}

func testCarouselCompactRender(t *testing.T) {
	out := renderCarouselCompactBlock(t, map[string]any{"component": "carousel-compact"}, CarouselCompactRuntime{Items: carouselCompactItems()})
	for _, want := range []string{
		`class="pb-ccc__item is-on"`, // first slide is active
		`fetchpriority="high"`,       // first slide preloads
		`href="/vod/1"`,
		`href="/vod/2"`,
		`data-pb-ccc-label`,
		`class="pb-ccc__dot is-on"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
	// the footer label is the first item's name.
	if !strings.Contains(out, "片一") {
		t.Fatal("footer label missing first item name")
	}
}

func testCarouselCompactEmpty(t *testing.T) {
	if out := renderCarouselCompactBlock(t, map[string]any{"component": "carousel-compact"}, CarouselCompactRuntime{}); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func testCarouselCompactArt(t *testing.T) {
	block := map[string]any{"component": "carousel-compact", "props": map[string]any{"bind": "art"}}
	out := renderCarouselCompactBlock(t, block, CarouselCompactRuntime{Items: carouselCompactItems()})
	if !strings.Contains(out, `data-cover-kind="book"`) {
		t.Fatalf("bind=art must emit data-cover-kind=book: %s", out)
	}
}

func testCarouselCompactOrient(t *testing.T) {
	// vod + vertical cover resolver -> vertical orientation on that slide.
	rt := CarouselCompactRuntime{
		Items: carouselCompactItems(),
		Cover: func(typeID int) *carouselcompact.Cover {
			if typeID == 1 {
				return &carouselcompact.Cover{Orient: carouselcompact.OrientVertical}
			}
			return nil
		},
	}
	out := renderCarouselCompactBlock(t, map[string]any{"component": "carousel-compact"}, rt)
	if !strings.Contains(out, `data-cover-orient="v"`) {
		t.Fatalf("vod slide with vertical cover must be vertical: %s", out)
	}
}

func testCarouselCompactEscaping(t *testing.T) {
	items := []carouselcompact.Item{
		{Name: `<script>alert(1)</script>`, Pic: "https://cdn.example.com/a.jpg", URL: "javascript:alert(1)", TypeID: 1},
	}
	out := renderCarouselCompactBlock(t, map[string]any{"component": "carousel-compact"}, CarouselCompactRuntime{Items: items})
	if strings.Contains(out, `<script>`) {
		t.Fatal("item name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testCarouselCompactSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "index/index",
		"regions": {
			"hero": [{"component": "carousel-compact", "props": {"bind": "vod", "type": 0, "num": 5, "by": "hits_day"}}]
		}
	}`)
	out := s.SanitizeHomepageStep(map[string]any{"page": page}, nil)
	page = asPage(out["page"])
	b := blockByComponent(page, "hero", "carousel-compact")
	if b == nil {
		t.Fatalf("carousel-compact block dropped from hero: %v", regionBlocksOf(page, "hero"))
	}
	if b["component"] != "carousel-compact" {
		t.Fatalf("component = %v, want carousel-compact", b["component"])
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "vod" || props["num"] != 5 || props["by"] != "hits_day" {
		t.Fatalf("sanitized props = %v, want bind vod num 5 by hits_day", props)
	}
}
