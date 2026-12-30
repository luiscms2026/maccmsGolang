package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	mangalist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-manga_list-template-twig"
)

// TestPB52 is the PB52 entry: it locks the manga_list component wiring — the
// page-tree -> typed-props -> HTML chain through the mangalist component —
// under stable sub-test names so `go test -run '^TestPB52$'` selects every case
// instead of matching zero tests.
func TestPB52(t *testing.T) {
	t.Run("props_defaults", testMangaListProps)
	t.Run("render_grid", testMangaListRender)
	t.Run("empty_no_body", testMangaListEmpty)
	t.Run("sanitizer_preserves", testMangaListSanitizerPreserves)
}

func renderMangaListBlock(t *testing.T, block map[string]any, rt MangaListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMangaList(&buf, block, rt); err != nil {
		t.Fatalf("RenderMangaList: %v", err)
	}
	return buf.String()
}

func testMangaListProps(t *testing.T) {
	block := map[string]any{"component": "manga_list", "props": map[string]any{"num": 20, "by": "hits", "order": "asc", "render": "grid", "card": "poster-v"}}
	p := MangaListProps(block)
	if p.Num != 20 || p.By != "hits" || p.Order != "asc" || p.Render != "grid" || p.Card != "poster-v" {
		t.Fatalf("props = %+v, want num 20 by hits order asc render grid card poster-v", p)
	}
	// absent props -> defaults.
	if p := MangaListProps(map[string]any{"component": "manga_list"}); p.Num != 10 || p.Render != "grid" || p.Card != "poster-v" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testMangaListRender(t *testing.T) {
	rt := MangaListRuntime{
		Items:        []mangalist.Item{1, 2},
		CoverClasses: func(p mangalist.Props) string { return "pb-cover" },
		Card: func(w io.Writer, it mangalist.Item) error {
			_, err := w.Write([]byte("<card>"))
			return err
		},
		Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
			_, err := w.Write([]byte("<footer>"))
			return err
		},
	}
	block := map[string]any{"component": "manga_list", "props": map[string]any{"num": 10}}
	out := renderMangaListBlock(t, block, rt)
	if !strings.Contains(out, "bili-grid pb-manga-list") || !strings.Contains(out, "<card><card>") {
		t.Fatalf("grid/cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func testMangaListEmpty(t *testing.T) {
	out := renderMangaListBlock(t, map[string]any{"component": "manga_list"}, MangaListRuntime{})
	if strings.Contains(out, "bili-grid") || strings.Contains(out, "pb-scroll-row") {
		t.Fatalf("empty list must not render body: %q", out)
	}
}

func testMangaListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "manga/show",
		"regions": {
			"content": [{"component": "manga_list", "props": {"num": 10, "by": "time", "order": "desc", "render": "grid", "card": "poster-v", "ratio": "3-4"}}]
		}
	}`)
	out := s.SanitizePbPage("manga/show", page)
	b := blockByComponent(asPage(out), "content", "manga_list")
	if b == nil {
		t.Fatal("manga_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 10 || props["by"] != "time" || props["card"] != "poster-v" {
		t.Fatalf("sanitized props = %v, want num 10 by time card poster-v", props)
	}
}
