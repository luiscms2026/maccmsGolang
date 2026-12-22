package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	artdetailnoveltemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-art_detail_novel-template-twig"
)

// TestPB29 is the PB29 entry: it locks the art_detail_novel component wiring —
// the page-tree -> typed-props -> HTML chain through the artdetailnoveltemplate
// component — under stable sub-test names so `go test -run '^TestPB29$'`
// selects every case instead of matching zero tests.
func TestPB29(t *testing.T) {
	t.Run("props_defaults", testArtNovelDefaults)
	t.Run("art_zero_renders_nothing", testArtNovelZero)
	t.Run("render_hero", testArtNovelHero)
	t.Run("show_toc_false", testArtNovelToggle)
	t.Run("escaping_name", testArtNovelEscaping)
	t.Run("sanitizer_preserves", testArtNovelSanitizerPreserves)
}

func renderArtNovelBlock(t *testing.T, block map[string]any, rt ArtDetailNovelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderArtDetailNovel(&buf, block, rt); err != nil {
		t.Fatalf("RenderArtDetailNovel: %v", err)
	}
	return buf.String()
}

func artNovelArt() artdetailnoveltemplate.Art {
	return artdetailnoveltemplate.Art{
		ArtID:    5,
		ArtName:  "示例小说",
		ArtPic:   "cover.jpg",
		ArtBlurb: "简介",
		ArtHits:  100,
		ArtUp:    10,
		TypeName: "玄幻",
		PageList: []artdetailnoveltemplate.Page{{Page: 1, Title: "第一章"}, {Page: 2}},
	}
}

func testArtNovelDefaults(t *testing.T) {
	rt := ArtDetailNovelRuntime{Art: artNovelArt()}
	out := renderArtNovelBlock(t, map[string]any{"component": "art_detail_novel"}, rt)
	if !strings.Contains(out, `data-component="art_detail_novel"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testArtNovelZero(t *testing.T) {
	rt := ArtDetailNovelRuntime{Art: artdetailnoveltemplate.Art{ArtID: 0}}
	if out := renderArtNovelBlock(t, map[string]any{"component": "art_detail_novel"}, rt); out != "" {
		t.Fatalf("art id 0 must render nothing, got %q", out)
	}
}

func testArtNovelHero(t *testing.T) {
	rt := ArtDetailNovelRuntime{Art: artNovelArt()}
	out := renderArtNovelBlock(t, map[string]any{"component": "art_detail_novel"}, rt)
	for _, want := range []string{
		"示例小说",
		"玄幻",
		`data-component="art_detail_novel"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("hero missing %q\nfull: %s", want, out)
		}
	}
	// hero stats: 阅读 hits + 点赞 up + 章 ch.
	if !strings.Contains(out, "阅读") || !strings.Contains(out, "点赞") {
		t.Fatal("hero stats missing")
	}
}

func testArtNovelToggle(t *testing.T) {
	rt := ArtDetailNovelRuntime{Art: artNovelArt()}
	block := map[string]any{"component": "art_detail_novel", "props": map[string]any{"show_toc": false}}
	out := renderArtNovelBlock(t, block, rt)
	if strings.Contains(out, `id="media-eps"`) {
		t.Fatal("show_toc=false must hide the TOC")
	}
}

func testArtNovelEscaping(t *testing.T) {
	art := artNovelArt()
	art.ArtName = `<script>alert(1)</script>`
	rt := ArtDetailNovelRuntime{Art: art}
	out := renderArtNovelBlock(t, map[string]any{"component": "art_detail_novel"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("art name must be HTML-escaped")
	}
}

func testArtNovelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/detail",
		"regions": {
			"content": [{"component": "art_detail_novel", "props": {"show_toc": true, "show_intro": true}}]
		}
	}`)
	out := s.SanitizePbPage("art/detail", page)
	b := blockByComponent(asPage(out), "content", "art_detail_novel")
	if b == nil {
		t.Fatal("art_detail_novel block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_toc"] != true || props["show_intro"] != true {
		t.Fatalf("sanitized props = %v, want show_toc/show_intro true", props)
	}
}
