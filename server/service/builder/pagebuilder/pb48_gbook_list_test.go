package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	gbooklist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-gbook_list-template-twig"
)

// TestPB48 is the PB48 entry: it locks the gbook_list component wiring — the
// page-tree -> typed-props -> HTML chain through the gbooklist component —
// under stable sub-test names so `go test -run '^TestPB48$'` selects every case
// instead of matching zero tests.
func TestPB48(t *testing.T) {
	t.Run("props_defaults", testGbookListProps)
	t.Run("render_items", testGbookListRender)
	t.Run("empty_list", testGbookListEmpty)
	t.Run("sanitizer_preserves", testGbookListSanitizerPreserves)
}

func renderGbookListBlock(t *testing.T, block map[string]any, rt GbookListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderGbookList(&buf, block, rt); err != nil {
		t.Fatalf("RenderGbookList: %v", err)
	}
	return buf.String()
}

func testGbookListProps(t *testing.T) {
	block := map[string]any{"component": "gbook_list", "props": map[string]any{"num": 10, "paging": false, "pageurl": "gbook/index", "title": "留言"}}
	p := GbookListProps(block)
	if p.Num != 10 || p.Paging || p.PageURL != "gbook/index" || p.Title != "留言" {
		t.Fatalf("props = %+v, want num 10 paging false pageurl gbook/index title 留言", p)
	}
	// absent props -> defaults (paging true, pageurl gbook/index).
	if p := GbookListProps(map[string]any{"component": "gbook_list"}); !p.Paging || p.PageURL != "gbook/index" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testGbookListRender(t *testing.T) {
	rt := GbookListRuntime{
		Items: []gbooklist.GbookItem{{GbookID: 1, GbookName: "张三", GbookContent: "留言内容"}},
		Total: 3,
	}
	block := map[string]any{"component": "gbook_list", "props": map[string]any{"paging": true}}
	out := renderGbookListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="gbook_list"`) || !strings.Contains(out, "张三") || !strings.Contains(out, "留言内容") {
		t.Fatalf("list missing: %s", out)
	}
	if !strings.Contains(out, "3") || !strings.Contains(out, "条") {
		t.Fatalf("count missing: %s", out)
	}
}

func testGbookListEmpty(t *testing.T) {
	out := renderGbookListBlock(t, map[string]any{"component": "gbook_list"}, GbookListRuntime{})
	if !strings.Contains(out, "还没有人留言哎") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func testGbookListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "gbook/index",
		"regions": {
			"content": [{"component": "gbook_list", "props": {"num": 20, "paging": true, "pageurl": "gbook/index"}}]
		}
	}`)
	out := s.SanitizePbPage("gbook/index", page)
	b := blockByComponent(asPage(out), "content", "gbook_list")
	if b == nil {
		t.Fatal("gbook_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 20 || props["paging"] != true || props["pageurl"] != "gbook/index" {
		t.Fatalf("sanitized props = %v, want num 20 paging true pageurl gbook/index", props)
	}
}
