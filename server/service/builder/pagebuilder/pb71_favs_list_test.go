package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	favslisttemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-favs_list-template-twig"
)

// TestPB71 is the PB71 entry: it locks the favs_list component wiring — the
// page-tree -> typed-props -> HTML chain through the favslisttemplate component
// — under stable sub-test names so `go test -run '^TestPB71$'` selects every
// case instead of matching zero tests.
func TestPB71(t *testing.T) {
	t.Run("render_rows", testFavsListRender)
	t.Run("render_empty", testFavsListEmpty)
	t.Run("sanitizer_preserves", testFavsListSanitizerPreserves)
}

func renderFavsListBlock(t *testing.T, block map[string]any, rt FavsListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderFavsList(&buf, block, rt); err != nil {
		t.Fatalf("RenderFavsList: %v", err)
	}
	return buf.String()
}

func testFavsListRender(t *testing.T) {
	rt := FavsListRuntime{
		Rows: []favslisttemplate.Row{
			{UlogID: 1, UlogMid: 1, Data: favslisttemplate.Item{Link: "/vod/1", Name: "电影1", Pic: "/p/1.jpg", TypeID: 1, TypeName: "电影"}},
		},
		Paging: favslisttemplate.Paging{RecordTotal: 1, PageTotal: 1},
	}
	block := map[string]any{"component": "favs_list"}
	out := renderFavsListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="favs_list"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "电影1") {
		t.Fatalf("fav row missing: %s", out)
	}
}

func testFavsListEmpty(t *testing.T) {
	out := renderFavsListBlock(t, map[string]any{"component": "favs_list"}, FavsListRuntime{})
	if !strings.Contains(out, `data-component="favs_list"`) {
		t.Fatalf("empty shell missing: %s", out)
	}
}

func testFavsListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/favs",
		"regions": {
			"content": [{"component": "favs_list"}]
		}
	}`)
	out := s.SanitizePbPage("user/favs", page)
	b := blockByComponent(asPage(out), "content", "favs_list")
	if b == nil {
		t.Fatal("favs_list block dropped from content")
	}
}
