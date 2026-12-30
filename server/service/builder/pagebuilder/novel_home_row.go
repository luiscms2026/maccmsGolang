package pagebuilder

import (
	"io"

	novelhomerow "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_row-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_home_row component
// (PB57). novel_home_row is a list block (palette: false, palette_inject: true)
// that renders a horizontal novel row. This entry bridges the JSON-shaped block
// ({"component":"novel_home_row","props":{"preset":"hot",...}}) to the typed
// novelhomerow component and passes the resolved novel rows + resolvers as
// runtime values.

// NovelHomeRowRuntime carries the resolved novel rows and SSR resolvers the
// novel_home_row template delegates to.
type NovelHomeRowRuntime struct {
	// Items is the already-fetched novel list (mac_art).
	Items []novelhomerow.Item
	// DetailURL resolves mac_url_art_detail(a).
	DetailURL func(item novelhomerow.Item) string
	// ImgURL resolves mac_url_img(pic).
	ImgURL func(pic string) string
	// ChapterRemarks renders the shared chapter_remarks partial.
	ChapterRemarks func(w io.Writer, remarks string) error
	// MoreBase is the resolved 更多 base href.
	MoreBase func() string
	// LangKnown mirrors mac_i18n_key.
	LangKnown func(text, key string) bool
	// The following are runtime-injected prop overrides.
	By           string
	TitleLang    string
	SubtitleLang string
	SectionID    string
}

// NovelHomeRowProps extracts the novel_home_row designer props (preset / title /
// subtitle / num) from a JSON-shaped block.
func NovelHomeRowProps(block map[string]any) novelhomerow.Props {
	props, _ := block["props"].(map[string]any)
	p := novelhomerow.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["preset"]; ok {
		p.Preset = stringOf(v)
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["subtitle"]; ok {
		p.Subtitle = strPtrValue(stringOf(v))
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	return p
}

// RenderNovelHomeRow renders one novel_home_row block (JSON-shaped) into w
// using the novelhomerow component. Props are read from block["props"] and
// merged with rt's runtime overrides; rt supplies the resolved novel rows and
// resolvers.
func RenderNovelHomeRow(w io.Writer, block map[string]any, rt NovelHomeRowRuntime) error {
	p := NovelHomeRowProps(block)
	p.By = rt.By
	p.TitleLang = rt.TitleLang
	p.SubtitleLang = rt.SubtitleLang
	p.SectionID = rt.SectionID
	return novelhomerow.Render(w, novelhomerow.Config{
		Props: p,
		Items: rt.Items,
		Resolvers: &novelhomerow.Resolvers{
			DetailURL:      rt.DetailURL,
			ImgURL:         rt.ImgURL,
			ChapterRemarks: rt.ChapterRemarks,
			MoreBase:       rt.MoreBase,
			LangKnown:      rt.LangKnown,
		},
	})
}

// FindNovelHomeRowBlock returns the first novel_home_row block in a page tree
// across all six regions.
func FindNovelHomeRowBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_home_row" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelHomeRowPage renders the novel_home_row block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderNovelHomeRowPage(w io.Writer, page map[string]any, rt NovelHomeRowRuntime) (bool, error) {
	block := FindNovelHomeRowBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelHomeRow(w, block, rt)
}
