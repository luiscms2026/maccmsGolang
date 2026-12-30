package pagebuilder

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	vodcarousel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-vod_carousel-template-twig"
)

// TestPB16 is the PB16 entry: it locks the vod_carousel component wiring — the
// page-tree -> typed-props -> HTML chain through the vodcarousel component —
// under stable sub-test names so `go test -run '^TestPB16$'` selects every case
// instead of matching zero tests.
func TestPB16(t *testing.T) {
	t.Run("props_defaults", testVodCarouselDefaults)
	t.Run("props_custom_level_fillby", testVodCarouselCustom)
	t.Run("render_item_slides", testVodCarouselItems)
	t.Run("render_ad_and_item_slides", testVodCarouselAds)
	t.Run("ad_only_renders_nothing", testVodCarouselAdOnly)
	t.Run("escaping_name_and_url", testVodCarouselEscaping)
	t.Run("sanitizer_preserves", testVodCarouselSanitizerPreserves)
}

func renderVodCarouselBlock(t *testing.T, block map[string]any, rt VodCarouselRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderVodCarousel(&buf, block, rt); err != nil {
		t.Fatalf("RenderVodCarousel: %v", err)
	}
	return buf.String()
}

func vodCarouselItemSlides() []vodcarousel.Slide {
	return vodcarousel.ItemSlides([]vodcarousel.Item{
		{Name: "片一", Pic: "https://cdn.example.com/a.jpg", PicWide: "https://cdn.example.com/a.jpg", URL: "/vod/1", TypeID: 1},
		{Name: "片二", Pic: "https://cdn.example.com/b.jpg", PicWide: "https://cdn.example.com/b.jpg", URL: "/vod/2", TypeID: 2},
	})
}

func testVodCarouselDefaults(t *testing.T) {
	out := renderVodCarouselBlock(t, map[string]any{"component": "vod_carousel"}, VodCarouselRuntime{Slides: vodCarouselItemSlides()})
	if !strings.Contains(out, `class="bili-feed__carousel pb-cf__carousel"`) {
		t.Fatalf("defaults: missing root: %s", out)
	}
	if strings.Contains(out, `data-cover-kind="book"`) {
		t.Fatal("defaults: bind=vod must not emit data-cover-kind=book")
	}
}

func testVodCarouselCustom(t *testing.T) {
	block := map[string]any{
		"component": "vod_carousel",
		"props":     map[string]any{"bind": "art", "level": "5", "fill_by": "hits_week", "by": "time"},
	}
	out := renderVodCarouselBlock(t, block, VodCarouselRuntime{Slides: vodCarouselItemSlides()})
	if !strings.Contains(out, `data-cover-kind="book"`) {
		t.Fatalf("bind=art must emit data-cover-kind=book: %s", out)
	}
}

func testVodCarouselItems(t *testing.T) {
	out := renderVodCarouselBlock(t, map[string]any{"component": "vod_carousel"}, VodCarouselRuntime{Slides: vodCarouselItemSlides()})
	for _, want := range []string{
		`class="bili-feed__slide is-on"`,
		`fetchpriority="high"`,
		`href="/vod/1"`,
		`href="/vod/2"`,
		`data-dir="-1"`, // prev nav
		`data-dir="1"`,  // next nav
		`class="bili-feed__dot is-on"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
}

func testVodCarouselAds(t *testing.T) {
	slides := []vodcarousel.Slide{
		vodcarousel.SlideFromItem(vodcarousel.Item{Name: "片一", Pic: "https://cdn.example.com/a.jpg", PicWide: "https://cdn.example.com/a.jpg", URL: "/vod/1"}),
		vodcarousel.SlideFromAd(vodcarousel.Ad{URL: "https://ad.example.com/", Note: "广告甲", PicHTML: template.HTML(`<picture><img src="https://ad.example.com/a.jpg" alt=""></picture>`)}),
	}
	out := renderVodCarouselBlock(t, map[string]any{"component": "vod_carousel"}, VodCarouselRuntime{Slides: slides})
	if !strings.Contains(out, `bili-feed__slide--ad`) {
		t.Fatalf("ad slide missing: %s", out)
	}
	if !strings.Contains(out, `href="https://ad.example.com/"`) {
		t.Fatal("ad slide missing href")
	}
	if !strings.Contains(out, "广告甲") {
		t.Fatal("ad slide missing note")
	}
	if !strings.Contains(out, `data-lang="string_ads_gg"`) {
		t.Fatal("ad slide missing 广告 badge")
	}
}

func testVodCarouselAdOnly(t *testing.T) {
	// ad-only slide list renders nothing (v11 `items is not empty` guard).
	slides := []vodcarousel.Slide{
		vodcarousel.SlideFromAd(vodcarousel.Ad{URL: "https://ad.example.com/", Note: "x", PicHTML: template.HTML(`<picture></picture>`)}),
	}
	if out := renderVodCarouselBlock(t, map[string]any{"component": "vod_carousel"}, VodCarouselRuntime{Slides: slides}); out != "" {
		t.Fatalf("ad-only must render nothing, got %q", out)
	}
}

func testVodCarouselEscaping(t *testing.T) {
	slides := []vodcarousel.Slide{
		vodcarousel.SlideFromItem(vodcarousel.Item{Name: `<script>alert(1)</script>`, Pic: "https://cdn.example.com/a.jpg", PicWide: "https://cdn.example.com/a.jpg", URL: "javascript:alert(1)"}),
	}
	out := renderVodCarouselBlock(t, map[string]any{"component": "vod_carousel"}, VodCarouselRuntime{Slides: slides})
	if strings.Contains(out, `<script>`) {
		t.Fatal("item name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testVodCarouselSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "index/index",
		"regions": {
			"hero": [{"component": "vod_carousel", "props": {"bind": "vod", "type": 0, "num": 6, "by": "hits_month", "level": "9", "fill_by": "hits_month"}}]
		}
	}`)
	out := s.SanitizeHomepageStep(map[string]any{"page": page}, nil)
	page = asPage(out["page"])
	b := blockByComponent(page, "hero", "vod_carousel")
	if b == nil {
		t.Fatal("vod_carousel block dropped from hero")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "vod" || props["num"] != 6 || props["by"] != "hits_month" || props["level"] != "9" {
		t.Fatalf("sanitized props = %v, want bind vod num 6 by hits_month level 9", props)
	}
}
