package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	novelhomezone "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_zone-template-twig"
)

// TestPB58 is the PB58 entry: it locks the novel_home_zone component wiring —
// the page-tree -> typed-props -> HTML chain through the novelhomezone
// component — under stable sub-test names so `go test -run '^TestPB58$'`
// selects every case instead of matching zero tests.
func TestPB58(t *testing.T) {
	t.Run("props_defaults", testNovelHomeZoneProps)
	t.Run("render_groups", testNovelHomeZoneRender)
	t.Run("empty_no_output", testNovelHomeZoneEmpty)
	t.Run("sanitizer_preserves", testNovelHomeZoneSanitizerPreserves)
}

func renderNovelHomeZoneBlock(t *testing.T, block map[string]any, rt NovelHomeZoneRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelHomeZone(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelHomeZone: %v", err)
	}
	return buf.String()
}

func testNovelHomeZoneProps(t *testing.T) {
	block := map[string]any{"component": "novel_home_zone", "props": map[string]any{"type_num": 6, "row_num": 12, "by": "hits"}}
	p := NovelHomeZoneProps(block)
	if p.TypeNum != 6 || p.RowNum != 12 || p.By != "hits" {
		t.Fatalf("props = %+v, want type_num 6 row_num 12 by hits", p)
	}
	// absent props -> defaults.
	if p := NovelHomeZoneProps(map[string]any{"component": "novel_home_zone"}); p.TypeNum != 4 || p.RowNum != 10 || p.By != "time" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testNovelHomeZoneRender(t *testing.T) {
	rt := NovelHomeZoneRuntime{
		Groups: []novelhomezone.Group{{TypeID: 1, Mode: "cover", Items: []novelhomezone.Item{"a"}}},
		SecHead: func(w io.Writer, title, lang, moreURL string) error {
			_, err := w.Write([]byte("<header>"))
			return err
		},
		Card: func(w io.Writer, it novelhomezone.Item) error {
			_, err := w.Write([]byte("<card>"))
			return err
		},
	}
	block := map[string]any{"component": "novel_home_zone", "props": map[string]any{"type_num": 4}}
	out := renderNovelHomeZoneBlock(t, block, rt)
	if !strings.Contains(out, `data-component="novel_home_zone"`) || !strings.Contains(out, "<header>") || !strings.Contains(out, "<card>") {
		t.Fatalf("zone missing: %s", out)
	}
	if !strings.Contains(out, `data-layout="cover"`) {
		t.Fatalf("cover group missing: %s", out)
	}
}

func testNovelHomeZoneEmpty(t *testing.T) {
	out := renderNovelHomeZoneBlock(t, map[string]any{"component": "novel_home_zone"}, NovelHomeZoneRuntime{})
	if out != "" {
		t.Fatalf("empty groups must yield no output, got %q", out)
	}
}

func testNovelHomeZoneSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"content": [{"component": "novel_home_zone", "props": {"type_num": 4, "row_num": 10, "by": "time"}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "content", "novel_home_zone")
	if b == nil {
		t.Fatal("novel_home_zone block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["type_num"]) != 4 || props["by"] != "time" {
		t.Fatalf("sanitized props = %v, want type_num 4 by time", props)
	}
}
