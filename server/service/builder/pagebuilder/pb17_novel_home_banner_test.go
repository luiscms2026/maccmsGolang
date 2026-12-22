package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	novelhomebanner "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-novel_home_banner-template-twig"
)

// TestPB17 is the PB17 entry: it locks the novel_home_banner component wiring
// — the page-tree -> typed-props -> HTML chain through the novelhomebanner
// component — under stable sub-test names so `go test -run '^TestPB17$'`
// selects every case instead of matching zero tests.
func TestPB17(t *testing.T) {
	t.Run("props_defaults_art", testNovelBannerDefaults)
	t.Run("props_bind_cta", testNovelBannerCta)
	t.Run("render_slides", testNovelBannerRender)
	t.Run("empty_items_render_nothing", testNovelBannerEmpty)
	t.Run("blurb_truncation", testNovelBannerBlurb)
	t.Run("escaping_name_and_url", testNovelBannerEscaping)
	t.Run("sanitizer_preserves", testNovelBannerSanitizerPreserves)
}

func renderNovelBannerBlock(t *testing.T, block map[string]any, rt NovelHomeBannerRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelHomeBanner(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelHomeBanner: %v", err)
	}
	return buf.String()
}

func novelBannerItems() []novelhomebanner.Item {
	return []novelhomebanner.Item{
		{Name: "小说一", Pic: "https://cdn.example.com/a.jpg", URL: "/art/1", Blurb: "简介一"},
		{Name: "小说二", Pic: "https://cdn.example.com/b.jpg", URL: "/art/2"},
	}
}

func testNovelBannerDefaults(t *testing.T) {
	out := renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{Items: novelBannerItems()})
	if !strings.Contains(out, `<section class="nv-banner" data-component="novel_home_banner"`) {
		t.Fatalf("defaults: missing section: %s", out)
	}
	// bind default art -> CTA 立即阅读.
	if !strings.Contains(out, "立即阅读") {
		t.Fatal("bind=art default CTA 立即阅读 missing")
	}
}

func testNovelBannerCta(t *testing.T) {
	// manga -> 开始阅读; vod -> 立即观看.
	out := renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner", "props": map[string]any{"bind": "manga"}}, NovelHomeBannerRuntime{Items: novelBannerItems()})
	if !strings.Contains(out, "开始阅读") {
		t.Fatal("bind=manga CTA 开始阅读 missing")
	}
	out = renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner", "props": map[string]any{"bind": "vod"}}, NovelHomeBannerRuntime{Items: novelBannerItems()})
	if !strings.Contains(out, "立即观看") {
		t.Fatal("bind=vod CTA 立即观看 missing")
	}
}

func testNovelBannerRender(t *testing.T) {
	out := renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{Items: novelBannerItems()})
	for _, want := range []string{
		`class="nv-banner__slide"`,
		`href="/art/1"`,
		`href="/art/2"`,
		`src="https://cdn.example.com/a.jpg"`,
		`data-dir="-1"`, // prev (len > 1)
		`data-dir="1"`,  // next
		`class="nv-banner__cta"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
	// single item -> no nav buttons.
	out = renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{Items: []novelhomebanner.Item{{Name: "x", Pic: "p", URL: "/art/1"}}})
	if strings.Contains(out, `data-dir="`) {
		t.Fatal("single item must not render nav buttons")
	}
}

func testNovelBannerEmpty(t *testing.T) {
	if out := renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{}); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func testNovelBannerBlurb(t *testing.T) {
	long := strings.Repeat("字", 50)
	out := renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{Items: []novelhomebanner.Item{{Name: "x", Pic: "p", URL: "/art/1", Blurb: long}}})
	// truncated to 42 runes + ellipsis.
	if !strings.Contains(out, strings.Repeat("字", 42)+"…") {
		t.Fatal("blurb must truncate to 42 runes with ellipsis")
	}
	// no blurb -> localized fallback 精选推荐.
	out = renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{Items: []novelhomebanner.Item{{Name: "x", Pic: "p", URL: "/art/1"}}})
	if !strings.Contains(out, "精选推荐") {
		t.Fatal("missing blurb fallback 精选推荐")
	}
}

func testNovelBannerEscaping(t *testing.T) {
	out := renderNovelBannerBlock(t, map[string]any{"component": "novel_home_banner"}, NovelHomeBannerRuntime{Items: []novelhomebanner.Item{{Name: `<script>alert(1)</script>`, Pic: "p", URL: "javascript:alert(1)", Blurb: "<b>x</b>"}}})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
	if strings.Contains(out, "<b>") {
		t.Fatal("blurb must be HTML-escaped")
	}
}

func testNovelBannerSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"hero": [{"component": "novel_home_banner", "props": {"bind": "art", "type": 0, "num": 6, "by": "hits_week"}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "hero", "novel_home_banner")
	if b == nil {
		t.Fatal("novel_home_banner block dropped from hero")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "art" || props["num"] != 6 || props["by"] != "hits_week" {
		t.Fatalf("sanitized props = %v, want bind art num 6 by hits_week", props)
	}
}
