package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	novelcatalog "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_catalog-template-twig"
)

// TestPB53 is the PB53 entry: it locks the novel_catalog component wiring — the
// page-tree -> typed-props -> HTML chain through the novelcatalog component —
// under stable sub-test names so `go test -run '^TestPB53$'` selects every case
// instead of matching zero tests.
func TestPB53(t *testing.T) {
	t.Run("props_defaults", testNovelCatalogProps)
	t.Run("render_catalog", testNovelCatalogRender)
	t.Run("sanitizer_preserves", testNovelCatalogSanitizerPreserves)
}

func renderNovelCatalogBlock(t *testing.T, block map[string]any, rt NovelCatalogRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelCatalog(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelCatalog: %v", err)
	}
	return buf.String()
}

func testNovelCatalogProps(t *testing.T) {
	block := map[string]any{"component": "novel_catalog", "props": map[string]any{"num": 30, "default_by": "hits", "show_search": false}}
	p := NovelCatalogProps(block)
	if p.Num != 30 || p.DefaultBy != "hits" {
		t.Fatalf("props = %+v, want num 30 default_by hits", p)
	}
	if p.ShowSearch == nil || *p.ShowSearch != false {
		t.Fatalf("show_search = %v, want false", p.ShowSearch)
	}
	// absent props -> defaults (num 20, default_by time).
	if p := NovelCatalogProps(map[string]any{"component": "novel_catalog"}); p.Num != 20 || p.DefaultBy != "time" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testNovelCatalogRender(t *testing.T) {
	rt := NovelCatalogRuntime{
		Context:  novelcatalog.Context{Filter: novelcatalog.Filter{Tid: 2}, BaseURL: "art/index", SearchURL: "art/search"},
		Items:    []novelcatalog.Item{1},
		Total:    5,
		TopTypes: func() []novelcatalog.TypeItem { return []novelcatalog.TypeItem{{TypeID: 2, TypeName: "玄幻"}} },
		Card: func(w io.Writer, it novelcatalog.Item) error {
			_, err := w.Write([]byte("<card>"))
			return err
		},
		Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
			_, err := w.Write([]byte("<footer>"))
			return err
		},
	}
	block := map[string]any{"component": "novel_catalog", "props": map[string]any{"num": 20}}
	out := renderNovelCatalogBlock(t, block, rt)
	if !strings.Contains(out, `data-component="novel_catalog"`) || !strings.Contains(out, "玄幻") || !strings.Contains(out, "共 5 本") {
		t.Fatalf("catalog missing: %s", out)
	}
	if !strings.Contains(out, "<card>") || !strings.Contains(out, "<footer>") {
		t.Fatalf("card/footer missing: %s", out)
	}
}

func testNovelCatalogSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"content": [{"component": "novel_catalog", "props": {"num": 20, "default_by": "time", "show_search": true, "show_count": true}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "content", "novel_catalog")
	if b == nil {
		t.Fatal("novel_catalog block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	// kitdata declares num as Type "integer" (the sanitizer only special-cases
	// "number", so "integer" falls through to the string path); phpIntCast
	// round-trips it correctly in NovelCatalogProps.
	if phpIntCast(props["num"]) != 20 || props["default_by"] != "time" {
		t.Fatalf("sanitized props = %v, want num 20 default_by time", props)
	}
}
