package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	carouselfullbleed "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-carousel-fullbleed-template-twig"
)

// TestPB15 is the PB15 entry: it locks the carousel-fullbleed component wiring
// — the page-tree -> typed-props -> HTML chain through the carouselfullbleed
// component — under stable sub-test names so `go test -run '^TestPB15$'`
// selects every case instead of matching zero tests.
func TestPB15(t *testing.T) {
	t.Run("props_defaults", testCarouselFullbleedDefaults)
	t.Run("props_custom", testCarouselFullbleedCustom)
	t.Run("render_slides", testCarouselFullbleedRender)
	t.Run("empty_items_render_nothing", testCarouselFullbleedEmpty)
	t.Run("bind_art_data_cover_kind", testCarouselFullbleedArt)
	t.Run("wide_image_suppresses_orient", testCarouselFullbleedWide)
	t.Run("escaping_name_and_url", testCarouselFullbleedEscaping)
	t.Run("sanitizer_preserves", testCarouselFullbleedSanitizerPreserves)
}

func renderCarouselFullbleedBlock(t *testing.T, block map[string]any, rt CarouselFullbleedRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderCarouselFullbleed(&buf, block, rt); err != nil {
		t.Fatalf("RenderCarouselFullbleed: %v", err)
	}
	return buf.String()
}

func carouselFullbleedItems() []carouselfullbleed.Item {
	return []carouselfullbleed.Item{
		{Name: "片一", Pic: "https://cdn.example.com/a.jpg", PicWide: "https://cdn.example.com/a-wide.jpg", URL: "/vod/1", TypeID: 1, Blurb: "简介一"},
		{Name: "片二", Pic: "https://cdn.example.com/b.jpg", PicWide: "https://cdn.example.com/b.jpg", URL: "/vod/2", TypeID: 2},
	}
}

func testCarouselFullbleedDefaults(t *testing.T) {
	out := renderCarouselFullbleedBlock(t, map[string]any{"component": "carousel-fullbleed"}, CarouselFullbleedRuntime{Items: carouselFullbleedItems()})
	if !strings.Contains(out, `<section class="pb-cfb"`) {
		t.Fatalf("defaults: missing section: %s", out)
	}
	if strings.Contains(out, `data-cover-kind="book"`) {
		t.Fatal("defaults: bind=vod must not emit data-cover-kind=book")
	}
}

func testCarouselFullbleedCustom(t *testing.T) {
	block := map[string]any{
		"component": "carousel-fullbleed",
		"props":     map[string]any{"bind": "manga", "by": "hits", "num": 3, "type": 2},
	}
	out := renderCarouselFullbleedBlock(t, block, CarouselFullbleedRuntime{Items: carouselFullbleedItems()})
	if !strings.Contains(out, `data-cover-orient="v"`) {
		t.Fatalf("manga slides (no wide image) must be vertical: %s", out)
	}
}

func testCarouselFullbleedRender(t *testing.T) {
	out := renderCarouselFullbleedBlock(t, map[string]any{"component": "carousel-fullbleed"}, CarouselFullbleedRuntime{Items: carouselFullbleedItems()})
	for _, want := range []string{
		`class="pb-cfb__slide is-on"`,
		`fetchpriority="high"`,
		`href="/vod/1"`,
		`href="/vod/2"`,
		`class="pb-cfb__title"`,
		`class="pb-cfb__sub"`, // blurb present on first slide
		`data-dir="-1"`,       // prev nav
		`data-dir="1"`,        // next nav
		`class="pb-cfb__dot is-on"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
	// the first slide uses the wide image (pic_wide != pic).
	if !strings.Contains(out, `src="https://cdn.example.com/a-wide.jpg"`) {
		t.Fatal("first slide must use pic_wide")
	}
}

func testCarouselFullbleedEmpty(t *testing.T) {
	if out := renderCarouselFullbleedBlock(t, map[string]any{"component": "carousel-fullbleed"}, CarouselFullbleedRuntime{}); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func testCarouselFullbleedArt(t *testing.T) {
	block := map[string]any{"component": "carousel-fullbleed", "props": map[string]any{"bind": "art"}}
	out := renderCarouselFullbleedBlock(t, block, CarouselFullbleedRuntime{Items: carouselFullbleedItems()})
	if !strings.Contains(out, `data-cover-kind="book"`) {
		t.Fatalf("bind=art must emit data-cover-kind=book: %s", out)
	}
}

func testCarouselFullbleedWide(t *testing.T) {
	// A distinct wide image (pic_wide != pic) suppresses the vertical
	// orientation entirely (the wide bleed is already landscape).
	items := []carouselfullbleed.Item{
		{Name: "x", Pic: "https://cdn.example.com/a.jpg", PicWide: "https://cdn.example.com/a-wide.jpg", URL: "/vod/1", TypeID: 1},
	}
	out := renderCarouselFullbleedBlock(t, map[string]any{"component": "carousel-fullbleed"}, CarouselFullbleedRuntime{Items: items, Cover: func(int) *carouselfullbleed.Cover {
		return &carouselfullbleed.Cover{Orient: carouselfullbleed.OrientVertical}
	}})
	if strings.Contains(out, `data-cover-orient="v"`) {
		t.Fatalf("distinct wide image must suppress data-cover-orient: %s", out)
	}
}

func testCarouselFullbleedEscaping(t *testing.T) {
	items := []carouselfullbleed.Item{
		{Name: `<script>alert(1)</script>`, Pic: "https://cdn.example.com/a.jpg", PicWide: "https://cdn.example.com/a.jpg", URL: "javascript:alert(1)", TypeID: 1, Blurb: "<b>简介</b>"},
	}
	out := renderCarouselFullbleedBlock(t, map[string]any{"component": "carousel-fullbleed"}, CarouselFullbleedRuntime{Items: items})
	if strings.Contains(out, `<script>`) {
		t.Fatal("item name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
	if strings.Contains(out, "<b>") {
		t.Fatal("blurb must be HTML-escaped (already plain text)")
	}
}

func testCarouselFullbleedSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "index/index",
		"regions": {
			"hero": [{"component": "carousel-fullbleed", "props": {"bind": "vod", "type": 0, "num": 6, "by": "hits"}}]
		}
	}`)
	out := s.SanitizeHomepageStep(map[string]any{"page": page}, nil)
	page = asPage(out["page"])
	b := blockByComponent(page, "hero", "carousel-fullbleed")
	if b == nil {
		t.Fatal("carousel-fullbleed block dropped from hero")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "vod" || props["num"] != 6 || props["by"] != "hits" {
		t.Fatalf("sanitized props = %v, want bind vod num 6 by hits", props)
	}
}
