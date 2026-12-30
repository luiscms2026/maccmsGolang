package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	novelhomegrid "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_grid-template-twig"
)

// TestPB56 is the PB56 entry: it locks the novel_home_grid component wiring —
// the page-tree -> typed-props -> HTML chain through the novelhomegrid
// component — under stable sub-test names so `go test -run '^TestPB56$'`
// selects every case instead of matching zero tests.
func TestPB56(t *testing.T) {
	t.Run("props_defaults", testNovelHomeGridProps)
	t.Run("render_grid", testNovelHomeGridRender)
	t.Run("empty_no_output", testNovelHomeGridEmpty)
	t.Run("sanitizer_preserves", testNovelHomeGridSanitizerPreserves)
}

func renderNovelHomeGridBlock(t *testing.T, block map[string]any, rt NovelHomeGridRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelHomeGrid(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelHomeGrid: %v", err)
	}
	return buf.String()
}

func testNovelHomeGridProps(t *testing.T) {
	block := map[string]any{"component": "novel_home_grid", "props": map[string]any{"title": "猜你喜欢", "num": 12, "by": "time", "exclude_ids": []any{float64(3), float64(5)}}}
	p := NovelHomeGridProps(block)
	if p.Num != 12 || p.By != "time" || p.Title != "猜你喜欢" {
		t.Fatalf("props = %+v, want num 12 by time title 猜你喜欢", p)
	}
	if len(p.ExcludeIDs) != 2 || p.ExcludeIDs[0] != 3 {
		t.Fatalf("exclude_ids = %v, want [3 5]", p.ExcludeIDs)
	}
	// absent props -> defaults.
	if p := NovelHomeGridProps(map[string]any{"component": "novel_home_grid"}); p.Num != 9 || p.By != "hits_month" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testNovelHomeGridRender(t *testing.T) {
	rt := NovelHomeGridRuntime{
		Items:     []novelhomegrid.Item{{ArtID: 1, ArtName: "书名1", ArtAuthor: "作者甲"}},
		DetailURL: func(it novelhomegrid.Item) string { return "/art/1" },
		LangKnown: func(text, key string) bool { return true },
	}
	block := map[string]any{"component": "novel_home_grid", "props": map[string]any{"num": 9}}
	out := renderNovelHomeGridBlock(t, block, rt)
	if !strings.Contains(out, `data-component="novel_home_grid"`) || !strings.Contains(out, "猜你喜欢") || !strings.Contains(out, "书名1") {
		t.Fatalf("grid missing: %s", out)
	}
}

func testNovelHomeGridEmpty(t *testing.T) {
	out := renderNovelHomeGridBlock(t, map[string]any{"component": "novel_home_grid"}, NovelHomeGridRuntime{})
	if out != "" {
		t.Fatalf("empty items must yield no output, got %q", out)
	}
}

func testNovelHomeGridSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"content": [{"component": "novel_home_grid", "props": {"title": "猜你喜欢", "num": 9, "by": "hits_month"}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "content", "novel_home_grid")
	if b == nil {
		t.Fatal("novel_home_grid block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 9 || props["by"] != "hits_month" {
		t.Fatalf("sanitized props = %v, want num 9 by hits_month", props)
	}
}
