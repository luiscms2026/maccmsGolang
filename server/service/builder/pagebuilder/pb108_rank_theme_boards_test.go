package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	rankthemeboards "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-rank-rank_theme_boards-template-twig"
)

// TestPB108 is the PB108 entry: it locks the rank_theme_boards component wiring
// — the page-tree -> typed-props -> HTML chain through the rankthemeboards
// component — under stable sub-test names so `go test -run '^TestPB108$'`
// selects every case instead of matching zero tests.
func TestPB108(t *testing.T) {
	t.Run("render_boards", testRankThemeBoardsRender)
	t.Run("sanitizer_preserves", testRankThemeBoardsSanitizerPreserves)
}

func renderRankThemeBoardsBlock(t *testing.T, block map[string]any, rt RankThemeBoardsRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderRankThemeBoards(&buf, block, rt); err != nil {
		t.Fatalf("RenderRankThemeBoards: %v", err)
	}
	return buf.String()
}

func testRankThemeBoardsRender(t *testing.T) {
	rt := RankThemeBoardsRuntime{
		Boards: func() []rankthemeboards.Board {
			return []rankthemeboards.Board{{Title: "电影榜", Mid: 1}}
		},
		Board: func(w io.Writer, b rankthemeboards.Board) error {
			_, err := w.Write([]byte("<board:" + b.Title + ">"))
			return err
		},
	}
	block := map[string]any{"component": "rank_theme_boards"}
	out := renderRankThemeBoardsBlock(t, block, rt)
	if !strings.Contains(out, `data-component="rank_theme_boards"`) || !strings.Contains(out, "<board:电影榜>") {
		t.Fatalf("boards missing: %s", out)
	}
}

func testRankThemeBoardsSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "rank/index",
		"regions": {
			"content": [{"component": "rank_theme_boards"}]
		}
	}`)
	out := s.SanitizePbPage("rank/index", page)
	b := blockByComponent(asPage(out), "content", "rank_theme_boards")
	if b == nil {
		t.Fatal("rank_theme_boards block dropped from content")
	}
}
