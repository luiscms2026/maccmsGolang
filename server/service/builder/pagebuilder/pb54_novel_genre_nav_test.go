package pagebuilder

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	novelgenrenav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_genre_nav-template-twig"
)

// TestPB54 is the PB54 entry: it locks the novel_genre_nav component wiring —
// the page-tree -> typed-props -> HTML chain through the novelgenrenav
// component — under stable sub-test names so `go test -run '^TestPB54$'`
// selects every case instead of matching zero tests.
func TestPB54(t *testing.T) {
	t.Run("props_defaults", testNovelGenreNavProps)
	t.Run("render_default_pair", testNovelGenreNavRender)
	t.Run("render_types_mode", testNovelGenreNavTypes)
	t.Run("sanitizer_preserves", testNovelGenreNavSanitizerPreserves)
}

func renderNovelGenreNavBlock(t *testing.T, block map[string]any, rt NovelGenreNavRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNovelGenreNav(&buf, block, rt); err != nil {
		t.Fatalf("RenderNovelGenreNav: %v", err)
	}
	return buf.String()
}

func testNovelGenreNavProps(t *testing.T) {
	block := map[string]any{"component": "novel_genre_nav", "props": map[string]any{"num": 20, "more_url": "art/type", "tabs_from_types": true}}
	p := NovelGenreNavProps(block)
	if p.Num != 20 || p.MoreURL != "art/type" || !p.TabsFromTypes {
		t.Fatalf("props = %+v, want num 20 more_url art/type tabs_from_types true", p)
	}
	// absent props -> defaults (num 16, more_url art/type).
	if p := NovelGenreNavProps(map[string]any{"component": "novel_genre_nav"}); p.Num != 16 || p.MoreURL != "art/type" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testNovelGenreNavRender(t *testing.T) {
	rt := NovelGenreNavRuntime{
		AllURL:   func() string { return "/art/show" },
		IndexURL: func() string { return "/art/index" },
		ModuleLabel: func() novelgenrenav.ModuleLabel {
			return novelgenrenav.ModuleLabel{Name: "小说", Lang: "string_novel"}
		},
	}
	block := map[string]any{"component": "novel_genre_nav", "props": map[string]any{"num": 16}}
	out := renderNovelGenreNavBlock(t, block, rt)
	if !strings.Contains(out, `data-component="novel_genre_nav"`) || !strings.Contains(out, "全部") || !strings.Contains(out, "小说") {
		t.Fatalf("default tabs missing: %s", out)
	}
}

func testNovelGenreNavTypes(t *testing.T) {
	rt := NovelGenreNavRuntime{
		Context: novelgenrenav.Context{CurTid: 2},
		TopTypes: func(max int) []novelgenrenav.TypeItem {
			return []novelgenrenav.TypeItem{{TypeID: 2, TypeName: "长篇"}, {TypeID: 3, TypeName: "短篇"}}
		},
		TypeURL: func(t novelgenrenav.TypeItem) string { return "/art/type/" + strconv.Itoa(t.TypeID) },
	}
	block := map[string]any{"component": "novel_genre_nav", "props": map[string]any{"tabs_from_types": true}}
	out := renderNovelGenreNavBlock(t, block, rt)
	if !strings.Contains(out, "nv-tabs--types") || !strings.Contains(out, "长篇") || !strings.Contains(out, "短篇") {
		t.Fatalf("types mode missing: %s", out)
	}
}

func testNovelGenreNavSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/index",
		"regions": {
			"hero": [{"component": "novel_genre_nav", "props": {"num": 16, "more_url": "art/type"}}]
		}
	}`)
	out := s.SanitizePbPage("art/index", page)
	b := blockByComponent(asPage(out), "hero", "novel_genre_nav")
	if b == nil {
		t.Fatal("novel_genre_nav block dropped from hero")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 16 || props["more_url"] != "art/type" {
		t.Fatalf("sanitized props = %v, want num 16 more_url art/type", props)
	}
}
