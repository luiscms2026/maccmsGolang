package pagebuilder

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	paging "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-paging-template-twig"
)

// TestPB59 is the PB59 entry: it locks the paging component wiring — the
// page-tree -> typed-props -> HTML chain through the paging component — under
// stable sub-test names so `go test -run '^TestPB59$'` selects every case
// instead of matching zero tests.
func TestPB59(t *testing.T) {
	t.Run("props_class", testPagingProps)
	t.Run("render_paging", testPagingRender)
	t.Run("single_page_no_output", testPagingSinglePage)
	t.Run("sanitizer_preserves", testPagingSanitizerPreserves)
}

func renderPagingBlock(t *testing.T, block map[string]any, rt PagingRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderPaging(&buf, block, rt); err != nil {
		t.Fatalf("RenderPaging: %v", err)
	}
	return buf.String()
}

func testPagingProps(t *testing.T) {
	block := map[string]any{"component": "paging", "props": map[string]any{"class": "custom-pg"}}
	if p := PagingProps(block); p.Class != "custom-pg" {
		t.Fatalf("class = %q, want custom-pg", p.Class)
	}
	if p := PagingProps(map[string]any{"component": "paging"}); p.Class != "pg" {
		t.Fatalf("default class = %q, want pg", p.Class)
	}
}

func testPagingRender(t *testing.T) {
	rt := PagingRuntime{
		Pg: paging.Pg{
			RecordTotal: 100, PageTotal: 10, PageCurrent: 3, PagePrev: 2, PageNext: 4,
			PageNumMin: 1, PageNumMax: 5, PageNum: []int{1, 2, 3, 4, 5}, PageURL: "art/index",
		},
		URLPage: func(pageURL string, page int) string { return "/" + pageURL + "/" + strconv.Itoa(page) },
	}
	block := map[string]any{"component": "paging"}
	out := renderPagingBlock(t, block, rt)
	if !strings.Contains(out, `data-mac-paging`) || !strings.Contains(out, "首页") || !strings.Contains(out, "尾页") {
		t.Fatalf("paging missing: %s", out)
	}
	if !strings.Contains(out, `href="/art/index/2"`) {
		t.Fatalf("page url missing: %s", out)
	}
}

func testPagingSinglePage(t *testing.T) {
	out := renderPagingBlock(t, map[string]any{"component": "paging"}, PagingRuntime{Pg: paging.Pg{RecordTotal: 10, PageTotal: 1}})
	if out != "" {
		t.Fatalf("single page must yield no output, got %q", out)
	}
}

func testPagingSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/show",
		"regions": {
			"content": [{"component": "paging", "props": {"class": "pg"}}]
		}
	}`)
	out := s.SanitizePbPage("art/show", page)
	b := blockByComponent(asPage(out), "content", "paging")
	if b == nil {
		t.Fatal("paging block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["class"] != "pg" {
		t.Fatalf("sanitized props = %v, want class pg", props)
	}
}
