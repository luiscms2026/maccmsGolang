package pagebuilder

import (
	"io"

	rankthemeboards "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-rank-rank_theme_boards-template-twig"
)

// This file is the pagebuilder runtime entry for the rank_theme_boards
// component (PB108). rank_theme_boards is a rank block (kind rank) that renders
// a list of np2_rank_board sections from the theme-design rank-boards config.
// This entry bridges the JSON-shaped block ({"component":"rank_theme_boards"})
// to the typed rankthemeboards component and passes the resolved board list +
// np2_rank_board renderer as runtime values. rank_theme_boards has no designer
// props.

// RankThemeBoardsRuntime carries the resolved SSR resolvers the
// rank_theme_boards template delegates to.
type RankThemeBoardsRuntime struct {
	// Boards resolves mac_rank_boards().
	Boards func() []rankthemeboards.Board
	// Board renders one np2_rank_board section.
	Board func(w io.Writer, b rankthemeboards.Board) error
}

// RenderRankThemeBoards renders one rank_theme_boards block (JSON-shaped) into
// w using the rankthemeboards component. The block has no designer props; rt
// supplies the resolved board list and renderer.
func RenderRankThemeBoards(w io.Writer, block map[string]any, rt RankThemeBoardsRuntime) error {
	return rankthemeboards.Render(w, rankthemeboards.Config{
		Props: rankthemeboards.DefaultProps(),
		Resolvers: &rankthemeboards.Resolvers{
			Boards: rt.Boards,
			Board:  rt.Board,
		},
	})
}

// FindRankThemeBoardsBlock returns the first rank_theme_boards block in a page
// tree across all six regions.
func FindRankThemeBoardsBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "rank_theme_boards" {
				return b
			}
		}
	}
	return nil
}

// RenderRankThemeBoardsPage renders the rank_theme_boards block of a page tree
// (the preset/page-tree -> HTML entry).
func RenderRankThemeBoardsPage(w io.Writer, page map[string]any, rt RankThemeBoardsRuntime) (bool, error) {
	block := FindRankThemeBoardsBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderRankThemeBoards(w, block, rt)
}
