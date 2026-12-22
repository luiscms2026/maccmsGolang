package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	mangahomerow "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-manga_home_row-template-twig"
)

// TestPB51 is the PB51 entry: it locks the manga_home_row component wiring —
// the page-tree -> typed-props -> HTML chain through the mangahomerow component
// — under stable sub-test names so `go test -run '^TestPB51$'` selects every
// case instead of matching zero tests.
func TestPB51(t *testing.T) {
	t.Run("props_by_title", testMangaHomeRowProps)
	t.Run("render_row", testMangaHomeRowRender)
	t.Run("empty_no_output", testMangaHomeRowEmpty)
	t.Run("sanitizer_preserves", testMangaHomeRowSanitizerPreserves)
}

func renderMangaHomeRowBlock(t *testing.T, block map[string]any, rt MangaHomeRowRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMangaHomeRow(&buf, block, rt); err != nil {
		t.Fatalf("RenderMangaHomeRow: %v", err)
	}
	return buf.String()
}

func testMangaHomeRowProps(t *testing.T) {
	block := map[string]any{"component": "manga_home_row", "props": map[string]any{"by": "time", "title": "最近更新", "subtitle": "追更不间断", "num": 10}}
	p := MangaHomeRowProps(block)
	if p.By != "time" || p.Title != "最近更新" || p.Num != 10 {
		t.Fatalf("props = %+v, want by time title 最近更新 num 10", p)
	}
	if p.Subtitle == nil || *p.Subtitle != "追更不间断" {
		t.Fatalf("subtitle = %v, want 追更不间断", p.Subtitle)
	}
	// absent props -> defaults (by hits, num 10, subtitle nil).
	if p := MangaHomeRowProps(map[string]any{"component": "manga_home_row"}); p.By != "hits" || p.Num != 10 || p.Subtitle != nil {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testMangaHomeRowRender(t *testing.T) {
	rt := MangaHomeRowRuntime{
		Items:     []mangahomerow.MangaItem{{MangaID: 1, MangaName: "热血漫", MangaPic: "/p/1.jpg", MangaClass: "热血, 冒险", MangaHits: 99}},
		DetailURL: func(it mangahomerow.MangaItem) string { return "/manga/1" },
		MoreHref:  func() string { return "/manga/show" },
		LangKnown: func(text, key string) bool { return true },
	}
	block := map[string]any{"component": "manga_home_row", "props": map[string]any{"by": "hits", "num": 10}}
	out := renderMangaHomeRowBlock(t, block, rt)
	if !strings.Contains(out, `data-component="manga_home_row"`) || !strings.Contains(out, "人气热门") || !strings.Contains(out, "热血漫") {
		t.Fatalf("row missing: %s", out)
	}
	if !strings.Contains(out, `mc-sec__more`) || !strings.Contains(out, "更多") {
		t.Fatalf("more link missing: %s", out)
	}
}

func testMangaHomeRowEmpty(t *testing.T) {
	out := renderMangaHomeRowBlock(t, map[string]any{"component": "manga_home_row"}, MangaHomeRowRuntime{})
	if out != "" {
		t.Fatalf("empty items must yield no output, got %q", out)
	}
}

func testMangaHomeRowSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "manga/index",
		"regions": {
			"content": [{"component": "manga_home_row", "props": {"by": "time", "num": 10, "title": "最近更新", "subtitle": "追更不间断"}}]
		}
	}`)
	out := s.SanitizePbPage("manga/index", page)
	b := blockByComponent(asPage(out), "content", "manga_home_row")
	if b == nil {
		t.Fatal("manga_home_row block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["by"] != "time" || props["num"] != 10 {
		t.Fatalf("sanitized props = %v, want by time num 10", props)
	}
}
