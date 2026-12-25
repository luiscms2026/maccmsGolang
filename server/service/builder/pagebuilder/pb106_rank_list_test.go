package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	ranklist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-rank-rank_list-template-twig"
)

// TestPB106 is the PB106 entry: it locks the rank_list component wiring — the
// page-tree -> typed-props -> HTML chain through the ranklist component — under
// stable sub-test names so `go test -run '^TestPB106$'` selects every case
// instead of matching zero tests.
func TestPB106(t *testing.T) {
	t.Run("props_defaults", testRankListProps)
	t.Run("render_rank", testRankListRender)
	t.Run("empty_list", testRankListEmpty)
	t.Run("sanitizer_preserves", testRankListSanitizerPreserves)
}

func renderRankListBlock(t *testing.T, block map[string]any, rt RankListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderRankList(&buf, block, rt); err != nil {
		t.Fatalf("RenderRankList: %v", err)
	}
	return buf.String()
}

func testRankListProps(t *testing.T) {
	block := map[string]any{"component": "rank_list", "props": map[string]any{"num": 10, "period": "month", "mid": 2}}
	p := RankListProps(block)
	if p.Num != 10 || p.Period != "month" || p.Mid != 2 {
		t.Fatalf("props = %+v, want num 10 period month mid 2", p)
	}
	// absent props -> defaults (num 5, period week, mid 1).
	if p := RankListProps(map[string]any{"component": "rank_list"}); p.Num != 5 || p.Period != "week" || p.Mid != 1 {
		t.Fatalf("default props = %+v", p)
	}
}

func testRankListRender(t *testing.T) {
	rt := RankListRuntime{
		Items: []ranklist.Item{{Name: "电影1", Pic: "/p/1.jpg", Href: "/vod/1", Meta: []string{"电影"}}},
	}
	block := map[string]any{"component": "rank_list", "props": map[string]any{"num": 5, "period": "week"}}
	out := renderRankListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="rank_list"`) || !strings.Contains(out, "电影1") || !strings.Contains(out, "本周排行") {
		t.Fatalf("rank missing: %s", out)
	}
}

func testRankListEmpty(t *testing.T) {
	out := renderRankListBlock(t, map[string]any{"component": "rank_list"}, RankListRuntime{})
	if !strings.Contains(out, "暂无排行数据") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func testRankListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "rank/index",
		"regions": {
			"content": [{"component": "rank_list", "props": {"num": 5, "period": "week", "mid": 1}}]
		}
	}`)
	out := s.SanitizePbPage("rank/index", page)
	b := blockByComponent(asPage(out), "content", "rank_list")
	if b == nil {
		t.Fatal("rank_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 5 || props["period"] != "week" {
		t.Fatalf("sanitized props = %v, want num 5 period week", props)
	}
}
