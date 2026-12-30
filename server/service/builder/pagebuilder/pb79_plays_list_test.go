package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	playslist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-plays_list-template-twig"
)

// TestPB79 is the PB79 entry: it locks the plays_list component wiring — the
// page-tree -> typed-props -> HTML chain through the playslist component —
// under stable sub-test names so `go test -run '^TestPB79$'` selects every case
// instead of matching zero tests.
func TestPB79(t *testing.T) {
	t.Run("props_show_clear", testPlaysListProps)
	t.Run("render_rows", testPlaysListRender)
	t.Run("sanitizer_preserves", testPlaysListSanitizerPreserves)
}

func renderPlaysListBlock(t *testing.T, block map[string]any, rt PlaysListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderPlaysList(&buf, block, rt); err != nil {
		t.Fatalf("RenderPlaysList: %v", err)
	}
	return buf.String()
}

func testPlaysListProps(t *testing.T) {
	block := map[string]any{"component": "plays_list", "props": map[string]any{"show_clear": false}}
	if p := PlaysListProps(block); p.ShowClear == nil || *p.ShowClear != false {
		t.Fatalf("show_clear = %v, want false", p.ShowClear)
	}
	if p := PlaysListProps(map[string]any{"component": "plays_list"}); p.ShowClear == nil || *p.ShowClear != true {
		t.Fatalf("default show_clear = %v, want true", p.ShowClear)
	}
}

func testPlaysListRender(t *testing.T) {
	rt := PlaysListRuntime{
		Rows: []playslist.Row{
			{UlogID: 1, UlogMid: 1, Data: playslist.Item{Link: "/vod/1", Name: "电影1", Pic: "/p/1.jpg", Type: playslist.ItemType{TypeID: 1, TypeName: "电影"}}},
		},
		Paging: playslist.Paging{RecordTotal: 1, PageTotal: 1},
	}
	block := map[string]any{"component": "plays_list", "props": map[string]any{"show_clear": true}}
	out := renderPlaysListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="plays_list"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "电影1") {
		t.Fatalf("play row missing: %s", out)
	}
}

func testPlaysListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/plays",
		"regions": {
			"content": [{"component": "plays_list", "props": {"show_clear": true}}]
		}
	}`)
	out := s.SanitizePbPage("user/plays", page)
	b := blockByComponent(asPage(out), "content", "plays_list")
	if b == nil {
		t.Fatal("plays_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_clear"] != true {
		t.Fatalf("sanitized props = %v, want show_clear true", props)
	}
}
