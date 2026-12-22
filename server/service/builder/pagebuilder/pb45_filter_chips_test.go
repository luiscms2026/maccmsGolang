package pagebuilder

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	filterchips "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-filter_chips-template-twig"
)

// TestPB45 is the PB45 entry: it locks the filter_chips component wiring — the
// page-tree -> typed-props -> HTML chain through the filterchips component —
// under stable sub-test names so `go test -run '^TestPB45$'` selects every case
// instead of matching zero tests.
func TestPB45(t *testing.T) {
	t.Run("props_flag", testFilterChipsFlag)
	t.Run("render_chips", testFilterChipsRender)
	t.Run("nil_seam_no_output", testFilterChipsNilSeam)
	t.Run("sanitizer_preserves", testFilterChipsSanitizerPreserves)
}

func renderFilterChipsBlock(t *testing.T, block map[string]any, rt FilterChipsRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderFilterChips(&buf, block, rt); err != nil {
		t.Fatalf("RenderFilterChips: %v", err)
	}
	return buf.String()
}

func testFilterChipsFlag(t *testing.T) {
	block := map[string]any{"component": "filter_chips", "props": map[string]any{"flag": "type"}}
	p := FilterChipsProps(block)
	if p.Flag != "type" {
		t.Fatalf("flag = %q, want type", p.Flag)
	}
	// absent prop -> empty (component normalizes to show).
	if p := FilterChipsProps(map[string]any{"component": "filter_chips"}); p.Flag != "" {
		t.Fatalf("absent flag = %q, want empty", p.Flag)
	}
}

func testFilterChipsRender(t *testing.T) {
	types := []filterchips.TypeItem{{TypeID: 2, TypeName: "喜剧"}, {TypeID: 3, TypeName: "动作"}}
	rt := FilterChipsRuntime{Resolvers: &filterchips.Resolvers{
		Types:      func() []filterchips.TypeItem { return types },
		TypeURL:    func(t filterchips.TypeItem, flag string) string { return "/vod/" + flag + "/" + strconv.Itoa(t.TypeID) },
		AllURL:     func() string { return "/vod/show" },
		TypeActive: func(t filterchips.TypeItem) bool { return t.TypeID == 2 },
	}}
	block := map[string]any{"component": "filter_chips", "props": map[string]any{"flag": "show"}}
	out := renderFilterChipsBlock(t, block, rt)
	if !strings.Contains(out, "data-filter-collapse") || !strings.Contains(out, "全部") {
		t.Fatalf("chips nav missing: %s", out)
	}
	if !strings.Contains(out, "喜剧") || !strings.Contains(out, "动作") {
		t.Fatalf("subtype chips missing: %s", out)
	}
}

func testFilterChipsNilSeam(t *testing.T) {
	out := renderFilterChipsBlock(t, map[string]any{"component": "filter_chips"}, FilterChipsRuntime{})
	if out != "" {
		t.Fatalf("nil resolvers must yield no output, got %q", out)
	}
}

func testFilterChipsSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/type",
		"regions": {
			"content": [{"component": "filter_chips", "props": {"flag": "show"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/type", page)
	b := blockByComponent(asPage(out), "content", "filter_chips")
	if b == nil {
		t.Fatal("filter_chips block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["flag"] != "show" {
		t.Fatalf("sanitized props = %v, want flag show", props)
	}
}
