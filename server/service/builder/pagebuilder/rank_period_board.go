package pagebuilder

import (
	"io"

	rankperiodboard "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-rank-rank_period_board-template-twig"
)

// This file is the pagebuilder runtime entry for the rank_period_board
// component (PB107). rank_period_board is a rank block (kind rank) that renders
// a day/week/month tab switcher plus three rank_list panels. This entry bridges
// the JSON-shaped block ({"component":"rank_period_board",
// "props":{"num":20,"period":"week",...}}) to the typed rankperiodboard
// component and passes the resolved rank base URL + rank_list renderer as
// runtime values.

// RankPeriodBoardRuntime carries the resolved SSR resolvers the
// rank_period_board template delegates to.
type RankPeriodBoardRuntime struct {
	// URL mirrors mac_url(action) for the rank base URL.
	URL func(action string) string
	// RankList renders the rank_list component for one period panel.
	RankList func(w io.Writer, num int, typeID int, mid int, period string) error
}

// RankPeriodBoardProps extracts the rank_period_board designer props (title /
// type / num / period / mid / hide_title) from a JSON-shaped block.
func RankPeriodBoardProps(block map[string]any) rankperiodboard.Props {
	props, _ := block["props"].(map[string]any)
	p := rankperiodboard.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["type"]; ok {
		p.Type = v
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["period"]; ok {
		p.Period = stringOf(v)
	}
	if v, ok := props["mid"]; ok {
		p.Mid = phpIntCast(v)
	}
	if v, ok := props["hide_title"]; ok {
		p.HideTitle = phpBool(v)
	}
	return p
}

// RenderRankPeriodBoard renders one rank_period_board block (JSON-shaped) into
// w using the rankperiodboard component. Props are read from block["props"]; rt
// supplies the resolved URL and rank_list renderer.
func RenderRankPeriodBoard(w io.Writer, block map[string]any, rt RankPeriodBoardRuntime) error {
	return rankperiodboard.Render(w, rankperiodboard.Config{
		Props: RankPeriodBoardProps(block),
		Resolvers: &rankperiodboard.Resolvers{
			URL:      rt.URL,
			RankList: rt.RankList,
		},
	})
}

// FindRankPeriodBoardBlock returns the first rank_period_board block in a page
// tree across all six regions.
func FindRankPeriodBoardBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "rank_period_board" {
				return b
			}
		}
	}
	return nil
}

// RenderRankPeriodBoardPage renders the rank_period_board block of a page tree
// (the preset/page-tree -> HTML entry).
func RenderRankPeriodBoardPage(w io.Writer, page map[string]any, rt RankPeriodBoardRuntime) (bool, error) {
	block := FindRankPeriodBoardBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderRankPeriodBoard(w, block, rt)
}
