package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	mangahomespotlight "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-manga_home_spotlight-template-twig"
)

// TestPB18 is the PB18 entry: it locks the manga_home_spotlight component
// wiring — the page-tree -> typed-props -> HTML chain through the
// mangahomespotlight component — under stable sub-test names so `go test -run
// '^TestPB18$'` selects every case instead of matching zero tests.
func TestPB18(t *testing.T) {
	t.Run("scaffold_produces_block", testMangaSpotScaffold)
	t.Run("props_defaults_manga", testMangaSpotDefaults)
	t.Run("props_cta_by_bind", testMangaSpotCta)
	t.Run("render_slides", testMangaSpotRender)
	t.Run("empty_items_render_nothing", testMangaSpotEmpty)
	t.Run("show_hero_false", testMangaSpotNoHero)
	t.Run("illegal_enum_rejected", testMangaSpotIllegal)
	t.Run("escaping_name_and_url", testMangaSpotEscaping)
	t.Run("sanitizer_preserves", testMangaSpotSanitizerPreserves)
}

func renderMangaSpotBlock(t *testing.T, block map[string]any, rt MangaHomeSpotlightRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMangaHomeSpotlight(&buf, block, rt); err != nil {
		t.Fatalf("RenderMangaHomeSpotlight: %v", err)
	}
	return buf.String()
}

func mangaSpotItems() []mangahomespotlight.Item {
	return []mangahomespotlight.Item{
		{Name: "漫画一", Pic: "https://cdn.example.com/a.jpg", URL: "/manga/1", Class: "热血,冒险", Blurb: "简介一"},
		{Name: "漫画二", Pic: "https://cdn.example.com/b.jpg", URL: "/manga/2", Remarks: "悬疑", Blurb: "简介二"},
	}
}

func testMangaSpotScaffold(t *testing.T) {
	page := NewScaffolder().DefaultPageForRoute("manga/index", "preset-clean")
	block := FindMangaHomeSpotlightBlock(page)
	if block == nil {
		t.Fatal("manga/index scaffold has no manga_home_spotlight block")
	}
	out := renderMangaSpotBlock(t, block, MangaHomeSpotlightRuntime{Items: mangaSpotItems()})
	if !strings.Contains(out, `data-component="manga_home_spotlight"`) {
		t.Fatalf("scaffold render missing data-component: %s", out)
	}
}

func testMangaSpotDefaults(t *testing.T) {
	out := renderMangaSpotBlock(t, map[string]any{"component": "manga_home_spotlight"}, MangaHomeSpotlightRuntime{Items: mangaSpotItems()})
	// default title 为你推荐 + subtitle Pick你的最爱！.
	if !strings.Contains(out, "为你推荐") || !strings.Contains(out, "Pick你的最爱！") {
		t.Fatal("default title/subtitle missing")
	}
}

func testMangaSpotCta(t *testing.T) {
	// manga -> CTA 立即阅读; vod -> 立即播放.
	out := renderMangaSpotBlock(t, map[string]any{"component": "manga_home_spotlight", "props": map[string]any{"bind": "vod"}}, MangaHomeSpotlightRuntime{Items: mangaSpotItems()})
	if !strings.Contains(out, "立即播放") {
		t.Fatal("bind=vod CTA 立即播放 missing")
	}
}

func testMangaSpotRender(t *testing.T) {
	out := renderMangaSpotBlock(t, map[string]any{"component": "manga_home_spotlight"}, MangaHomeSpotlightRuntime{Items: mangaSpotItems()})
	for _, want := range []string{
		`id="mc-pick"`,
		`data-spot-name`,
		`href="/manga/1"`,
		`data-img="https://cdn.example.com/a.jpg"`,
		`class="mc-spot__thumb is-on"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
	// first item's class tags render.
	if !strings.Contains(out, "热血") || !strings.Contains(out, "冒险") {
		t.Fatal("class tags missing")
	}
}

func testMangaSpotEmpty(t *testing.T) {
	if out := renderMangaSpotBlock(t, map[string]any{"component": "manga_home_spotlight"}, MangaHomeSpotlightRuntime{}); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func testMangaSpotNoHero(t *testing.T) {
	block := map[string]any{"component": "manga_home_spotlight", "props": map[string]any{"show_hero": false}}
	out := renderMangaSpotBlock(t, block, MangaHomeSpotlightRuntime{Items: mangaSpotItems()})
	if !strings.Contains(out, `pb-manga-spot--no-hero`) {
		t.Fatal("show_hero=false must add --no-hero modifier")
	}
	if strings.Contains(out, `mc-spot__hero-wrap`) {
		t.Fatal("show_hero=false must hide the hero column")
	}
}

func testMangaSpotIllegal(t *testing.T) {
	cases := []map[string]any{
		{"bind": "nope"},
		{"by": "bad"},
		{"num": 99},
	}
	for _, props := range cases {
		block := map[string]any{"component": "manga_home_spotlight", "props": props}
		var buf bytes.Buffer
		if err := RenderMangaHomeSpotlight(&buf, block, MangaHomeSpotlightRuntime{Items: mangaSpotItems()}); err == nil {
			t.Fatalf("RenderMangaHomeSpotlight(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderMangaHomeSpotlight(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}
}

func testMangaSpotEscaping(t *testing.T) {
	items := []mangahomespotlight.Item{
		{Name: `<script>alert(1)</script>`, Pic: "javascript:alert(1)", URL: "javascript:alert(1)", Blurb: "<b>x</b>"},
	}
	out := renderMangaSpotBlock(t, map[string]any{"component": "manga_home_spotlight"}, MangaHomeSpotlightRuntime{Items: items})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
	if strings.Contains(out, "<b>") {
		t.Fatal("blurb must be stripped/escaped")
	}
}

func testMangaSpotSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "manga/index",
		"regions": {
			"content": [{"component": "manga_home_spotlight", "props": {"bind": "manga", "num": 7, "by": "hits_month", "title": "为你推荐", "subtitle": "Pick你的最爱！"}}]
		}
	}`)
	out := s.SanitizePbPage("manga/index", page)
	b := blockByComponent(asPage(out), "content", "manga_home_spotlight")
	if b == nil {
		t.Fatal("manga_home_spotlight block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "manga" || props["num"] != 7 || props["by"] != "hits_month" {
		t.Fatalf("sanitized props = %v, want bind manga num 7 by hits_month", props)
	}
}
