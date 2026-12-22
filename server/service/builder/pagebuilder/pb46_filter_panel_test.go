package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	filterpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-filter_panel-template-twig"
)

// TestPB46 is the PB46 entry: it locks the filter_panel component wiring — the
// page-tree -> typed-props -> HTML chain through the filterpanel component —
// under stable sub-test names so `go test -run '^TestPB46$'` selects every case
// instead of matching zero tests.
func TestPB46(t *testing.T) {
	t.Run("props_preset", testFilterPanelProps)
	t.Run("render_vod_show", testFilterPanelRender)
	t.Run("nil_seam_no_output", testFilterPanelNilSeam)
	t.Run("sanitizer_preserves", testFilterPanelSanitizerPreserves)
}

func renderFilterPanelBlock(t *testing.T, block map[string]any, rt FilterPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderFilterPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderFilterPanel: %v", err)
	}
	return buf.String()
}

func testFilterPanelProps(t *testing.T) {
	block := map[string]any{"component": "filter_panel", "props": map[string]any{"preset": "art_show", "show_letter": true}}
	p := FilterPanelProps(block)
	if p.Preset != "art_show" || !p.ShowLetter {
		t.Fatalf("props = %+v, want preset art_show show_letter true", p)
	}
	// absent props -> zero value (component normalizes preset to vod_show).
	if p := FilterPanelProps(map[string]any{"component": "filter_panel"}); p.Preset != "" || p.ShowLetter {
		t.Fatalf("absent props = %+v, want zero", p)
	}
}

func testFilterPanelRender(t *testing.T) {
	rt := FilterPanelRuntime{Resolvers: &filterpanel.Resolvers{
		Param: map[string]string{"class": "喜剧"},
		FieldItems: func(field string) []filterpanel.Option {
			if field == "class" {
				return []filterpanel.Option{{Value: "喜剧"}, {Value: "动作"}}
			}
			return nil
		},
		SubtypeItems: func() []filterpanel.TypeItem { return []filterpanel.TypeItem{{TypeID: 2, TypeName: "电影"}} },
		RowURL:       func(row filterpanel.Row, field, val string) string { return "/vod/" + field + "/" + val },
		LangKnown:    func(text, key string) bool { return true },
	}}
	block := map[string]any{"component": "filter_panel", "props": map[string]any{"preset": "vod_show"}}
	out := renderFilterPanelBlock(t, block, rt)
	if !strings.Contains(out, "data-filter-collapse") || !strings.Contains(out, "喜剧") || !strings.Contains(out, "动作") {
		t.Fatalf("filter rows missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="string_show_leixing"`) {
		t.Fatalf("label i18n missing: %s", out)
	}
}

func testFilterPanelNilSeam(t *testing.T) {
	out := renderFilterPanelBlock(t, map[string]any{"component": "filter_panel", "props": map[string]any{"preset": "vod_show"}}, FilterPanelRuntime{})
	if out != "" {
		t.Fatalf("nil resolvers must yield no output, got %q", out)
	}
}

func testFilterPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/show",
		"regions": {
			"content": [{"component": "filter_panel", "props": {"preset": "vod_show", "show_letter": true}}]
		}
	}`)
	out := s.SanitizePbPage("vod/show", page)
	b := blockByComponent(asPage(out), "content", "filter_panel")
	if b == nil {
		t.Fatal("filter_panel block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["preset"] != "vod_show" || props["show_letter"] != true {
		t.Fatalf("sanitized props = %v, want preset vod_show show_letter true", props)
	}
}
