package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	novelhomerow "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_row-template-twig"
)

// TestPB57 is the PB57 entry: it locks the novel_home_row component wiring —
// the page-tree -> typed-props -> HTML chain through the novelhomerow component
// — under stable sub-test names so `go test -run '^TestPB57$'` selects every
// case instead of matching zero tests.
func TestPB57(t *testing.T) {
	t.Run("props_preset", testNovelHomeRowProps)
	t.Run("render_row", testNovelHomeRowRender)
	t.Run("empty_no_output", testNovelHomeRowEmpty)
	t.Run("sanitizer_preserves", testNovelHomeRowSanitizerPreserves)
}

func renderNovelHomeRowBlock(t *testing.T, block map[string]any, rt NovelHomeRowRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelHomeRow(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelHomeRow: %v", err)
	}
	return buf.String()
}

func testNovelHomeRowProps(t *testing.T) {
	block := map[string]any{"component": "novel_home_row", "props": map[string]any{"preset": "new", "num": 16}}
	p := NovelHomeRowProps(block)
	if p.Preset != "new" || p.Num != 16 {
		t.Fatalf("props = %+v, want preset new num 16", p)
	}
	// absent props -> defaults (preset hot, num 12).
	if p := NovelHomeRowProps(map[string]any{"component": "novel_home_row"}); p.Preset != "hot" || p.Num != 12 {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testNovelHomeRowRender(t *testing.T) {
	rt := NovelHomeRowRuntime{
		Items:     []novelhomerow.Item{{ArtID: 1, ArtName: "书名1", ArtAuthor: "作者甲"}},
		DetailURL: func(it novelhomerow.Item) string { return "/art/1" },
		MoreBase:  func() string { return "/art/show" },
		LangKnown: func(text, key string) bool { return true },
	}
	block := map[string]any{"component": "novel_home_row", "props": map[string]any{"preset": "hot"}}
	out := renderNovelHomeRowBlock(t, block, rt)
	if !strings.Contains(out, `data-component="novel_home_row"`) || !strings.Contains(out, "人气推荐") || !strings.Contains(out, "书名1") {
		t.Fatalf("row missing: %s", out)
	}
}

func testNovelHomeRowEmpty(t *testing.T) {
	out := renderNovelHomeRowBlock(t, map[string]any{"component": "novel_home_row"}, NovelHomeRowRuntime{})
	if out != "" {
		t.Fatalf("empty items must yield no output, got %q", out)
	}
}

func testNovelHomeRowSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"content": [{"component": "novel_home_row", "props": {"preset": "hot", "num": 12}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "content", "novel_home_row")
	if b == nil {
		t.Fatal("novel_home_row block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["preset"] != "hot" || phpIntCast(props["num"]) != 12 {
		t.Fatalf("sanitized props = %v, want preset hot num 12", props)
	}
}
