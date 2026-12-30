package pagebuilder

import (
	"io"

	novelhomegrid "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_grid-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_home_grid component
// (PB56). novel_home_grid is a list block (palette: false, palette_inject: true)
// that renders the "猜你喜欢" novel grid. This entry bridges the JSON-shaped
// block ({"component":"novel_home_grid","props":{"num":9,...}}) to the typed
// novelhomegrid component and passes the resolved novel rows + resolvers as
// runtime values.

// NovelHomeGridRuntime carries the resolved novel rows and SSR resolvers the
// novel_home_grid template delegates to.
type NovelHomeGridRuntime struct {
	// Items is the already-fetched novel list (mac_art, exclude_ids-filtered).
	Items []novelhomegrid.Item
	// ThemeAsset resolves mac_theme_asset(path) (the wordmark img).
	ThemeAsset func(path string) string
	// DetailURL resolves mac_url_art_detail(a).
	DetailURL func(item novelhomegrid.Item) string
	// ImgURL resolves mac_url_img(pic).
	ImgURL func(pic string) string
	// BookCoverEmpty renders the shared book_cover_empty partial.
	BookCoverEmpty func(w io.Writer) error
	// ChapterRemarks renders the shared chapter_remarks partial.
	ChapterRemarks func(w io.Writer, remarks string) error
	// ModuleLabel resolves mac_module_label(2).
	ModuleLabel func() novelhomegrid.ModuleLabel
	// LangKnown mirrors mac_i18n_key.
	LangKnown func(text, key string) bool
	// The following are runtime-injected prop overrides.
	TitleLang    string
	SubtitleLang string
	SectionID    string
}

// NovelHomeGridProps extracts the novel_home_grid designer props (title /
// title_art / subtitle / num / by / exclude_ids) from a JSON-shaped block.
func NovelHomeGridProps(block map[string]any) novelhomegrid.Props {
	props, _ := block["props"].(map[string]any)
	p := novelhomegrid.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_art"]; ok {
		p.TitleArt = phpBool(v)
	}
	if v, ok := props["subtitle"]; ok {
		p.Subtitle = stringOf(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["exclude_ids"]; ok {
		if ids, err := intSliceOf(v); err == nil {
			p.ExcludeIDs = ids
		}
	}
	return p
}

// RenderNovelHomeGrid renders one novel_home_grid block (JSON-shaped) into w
// using the novelhomegrid component. Props are read from block["props"] and
// merged with rt's runtime overrides; rt supplies the resolved novel rows and
// resolvers.
func RenderNovelHomeGrid(w io.Writer, block map[string]any, rt NovelHomeGridRuntime) error {
	p := NovelHomeGridProps(block)
	p.TitleLang = rt.TitleLang
	p.SubtitleLang = rt.SubtitleLang
	p.SectionID = rt.SectionID
	return novelhomegrid.Render(w, novelhomegrid.Config{
		Props: p,
		Items: rt.Items,
		Resolvers: &novelhomegrid.Resolvers{
			ThemeAsset:     rt.ThemeAsset,
			DetailURL:      rt.DetailURL,
			ImgURL:         rt.ImgURL,
			BookCoverEmpty: rt.BookCoverEmpty,
			ChapterRemarks: rt.ChapterRemarks,
			ModuleLabel:    rt.ModuleLabel,
			LangKnown:      rt.LangKnown,
		},
	})
}

// FindNovelHomeGridBlock returns the first novel_home_grid block in a page tree
// across all six regions.
func FindNovelHomeGridBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_home_grid" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelHomeGridPage renders the novel_home_grid block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderNovelHomeGridPage(w io.Writer, page map[string]any, rt NovelHomeGridRuntime) (bool, error) {
	block := FindNovelHomeGridBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelHomeGrid(w, block, rt)
}
