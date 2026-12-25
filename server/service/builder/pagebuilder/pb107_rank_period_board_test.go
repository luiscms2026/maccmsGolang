package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// TestPB107 is the PB107 entry: it locks the rank_period_board component wiring
// — the page-tree -> typed-props -> HTML chain through the rankperiodboard
// component — under stable sub-test names so `go test -run '^TestPB107$'`
// selects every case instead of matching zero tests.
func TestPB107(t *testing.T) {
	t.Run("props_defaults", testRankPeriodBoardProps)
	t.Run("render_board", testRankPeriodBoardRender)
	t.Run("sanitizer_preserves", testRankPeriodBoardSanitizerPreserves)
}

func renderRankPeriodBoardBlock(t *testing.T, block map[string]any, rt RankPeriodBoardRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderRankPeriodBoard(&buf, block, rt); err != nil {
		t.Fatalf("RenderRankPeriodBoard: %v", err)
	}
	return buf.String()
}

func testRankPeriodBoardProps(t *testing.T) {
	block := map[string]any{"component": "rank_period_board", "props": map[string]any{"num": 30, "period": "month", "mid": 2}}
	p := RankPeriodBoardProps(block)
	if p.Num != 30 || p.Period != "month" || p.Mid != 2 {
		t.Fatalf("props = %+v, want num 30 period month mid 2", p)
	}
	if p := RankPeriodBoardProps(map[string]any{"component": "rank_period_board"}); p.Num != 20 || p.Period != "week" {
		t.Fatalf("default props = %+v", p)
	}
}

func testRankPeriodBoardRender(t *testing.T) {
	rt := RankPeriodBoardRuntime{
		URL: func(action string) string { return "/" + action },
		RankList: func(w io.Writer, num, typeID, mid int, period string) error {
			_, err := w.Write([]byte("<rank:" + period + ">"))
			return err
		},
	}
	block := map[string]any{"component": "rank_period_board", "props": map[string]any{"num": 20, "period": "week"}}
	out := renderRankPeriodBoardBlock(t, block, rt)
	if !strings.Contains(out, `data-component="rank_period_board"`) || !strings.Contains(out, "日榜") || !strings.Contains(out, "周榜") || !strings.Contains(out, "月榜") {
		t.Fatalf("board missing: %s", out)
	}
	if !strings.Contains(out, "<rank:week>") {
		t.Fatalf("panels missing: %s", out)
	}
}

func testRankPeriodBoardSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "rank/index",
		"regions": {
			"content": [{"component": "rank_period_board", "props": {"num": 20, "period": "week", "mid": 1}}]
		}
	}`)
	out := s.SanitizePbPage("rank/index", page)
	b := blockByComponent(asPage(out), "content", "rank_period_board")
	if b == nil {
		t.Fatal("rank_period_board block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 20 || props["period"] != "week" {
		t.Fatalf("sanitized props = %v, want num 20 period week", props)
	}
}
