package pagebuilder

import (
	"io"

	ranklist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-rank-rank_list-template-twig"
)

// This file is the pagebuilder runtime entry for the rank_list component
// (PB106). rank_list is a rank block (kind rank) that renders a ranked content
// list (top cover cards / text-only rows) plus an optional fill grid. This
// entry bridges the JSON-shaped block ({"component":"rank_list",
// "props":{"num":5,"period":"week",...}}) to the typed ranklist component and
// passes the resolved ranked items + fill items + resolvers as runtime values.

// RankListRuntime carries the resolved ranked items and SSR resolvers the
// rank_list template delegates to.
type RankListRuntime struct {
	// Context is the runtime context (maccms.path_tpl for the fallback svg).
	Context ranklist.Context
	// Items is the already-resolved ranked list.
	Items []ranklist.Item
	// FillItems is the already-resolved fill ("点赞最多") list.
	FillItems []ranklist.Item
	// ImgURL mirrors mac_url_img.
	ImgURL func(pic string) string
	// TypeCover mirrors mac_type_cover.
	TypeCover func(typeID int) *ranklist.TypeCover
	// ChapterRemarks renders the shared chapter_remarks partial (manga).
	ChapterRemarks func(w io.Writer, remarks string) error
	// EpisodeRemarks renders the shared episode_remarks partial (vod).
	EpisodeRemarks func(w io.Writer, remarks string) error
	// The following are runtime-injected prop overrides.
	HideTitle bool
	TitleLang string
	TypeName  string
}

// RankListProps extracts the rank_list designer props (title / type / num /
// period / fill / fill_num / mid) from a JSON-shaped block.
func RankListProps(block map[string]any) ranklist.Props {
	props, _ := block["props"].(map[string]any)
	p := ranklist.DefaultProps()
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
	if v, ok := props["fill"]; ok {
		p.Fill = phpBool(v)
	}
	if v, ok := props["fill_num"]; ok {
		p.FillNum = phpIntCast(v)
	}
	if v, ok := props["mid"]; ok {
		p.Mid = phpIntCast(v)
	}
	return p
}

// RenderRankList renders one rank_list block (JSON-shaped) into w using the
// ranklist component. Props are read from block["props"]; rt supplies the
// resolved items, fill items and resolvers.
func RenderRankList(w io.Writer, block map[string]any, rt RankListRuntime) error {
	p := RankListProps(block)
	p.HideTitle = rt.HideTitle
	p.TitleLang = rt.TitleLang
	p.TypeName = rt.TypeName
	return ranklist.Render(w, ranklist.Config{
		Props:     p,
		Context:   rt.Context,
		Items:     rt.Items,
		FillItems: rt.FillItems,
		Resolvers: &ranklist.Resolvers{
			ImgURL:         rt.ImgURL,
			TypeCover:      rt.TypeCover,
			ChapterRemarks: rt.ChapterRemarks,
			EpisodeRemarks: rt.EpisodeRemarks,
		},
	})
}

// FindRankListBlock returns the first rank_list block in a page tree across all
// six regions.
func FindRankListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "rank_list" {
				return b
			}
		}
	}
	return nil
}

// RenderRankListPage renders the rank_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderRankListPage(w io.Writer, page map[string]any, rt RankListRuntime) (bool, error) {
	block := FindRankListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderRankList(w, block, rt)
}
