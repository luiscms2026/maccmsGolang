package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB55 is the PB55 entry: it locks the novel_home_dock component wiring —
// the page-tree -> typed-props -> HTML chain through the novelhomedock
// component — under stable sub-test names so `go test -run '^TestPB55$'`
// selects every case instead of matching zero tests.
func TestPB55(t *testing.T) {
	t.Run("render_dock", testNovelHomeDockRender)
	t.Run("sanitizer_preserves", testNovelHomeDockSanitizerPreserves)
}

func renderNovelHomeDockBlock(t *testing.T, block map[string]any, rt NovelHomeDockRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelHomeDock(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelHomeDock: %v", err)
	}
	return buf.String()
}

func testNovelHomeDockRender(t *testing.T) {
	rt := NovelHomeDockRuntime{CatURL: func() string { return "/art/show" }}
	block := map[string]any{"component": "novel_home_dock"}
	out := renderNovelHomeDockBlock(t, block, rt)
	if !strings.Contains(out, `data-component="novel_home_dock"`) || !strings.Contains(out, "排行榜") || !strings.Contains(out, "分类") {
		t.Fatalf("dock missing: %s", out)
	}
	if !strings.Contains(out, `href="/art/show"`) {
		t.Fatalf("cat href missing: %s", out)
	}
}

func testNovelHomeDockSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"content": [{"component": "novel_home_dock"}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "content", "novel_home_dock")
	if b == nil {
		t.Fatal("novel_home_dock block dropped from content")
	}
}
