package pagebuilder

import (
	"io"

	mangahomerow "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-manga_home_row-template-twig"
)

// This file is the pagebuilder runtime entry for the manga_home_row component
// (PB51). manga_home_row is a list block (palette: false, palette_inject: true)
// that renders a horizontal manga content row. This entry bridges the
// JSON-shaped block ({"component":"manga_home_row","props":{"by":"hits",...}})
// to the typed mangahomerow component and passes the resolved manga list +
// resolvers as runtime values.

// MangaHomeRowRuntime carries the resolved manga list and SSR resolvers the
// manga_home_row template delegates to.
type MangaHomeRowRuntime struct {
	// Items is the already-fetched manga list (mac_manga).
	Items []mangahomerow.MangaItem
	// DetailURL resolves mac_url_manga_detail(vo).
	DetailURL func(item mangahomerow.MangaItem) string
	// ImgURL resolves mac_url_img(pic).
	ImgURL func(pic string) string
	// SerialTip renders the shared manga_serial_tip partial.
	SerialTip func(w io.Writer, item mangahomerow.MangaItem) error
	// ChapterRemarks renders the shared chapter_remarks partial.
	ChapterRemarks func(w io.Writer, remarks string) error
	// MoreHref is the resolved "更多" href.
	MoreHref func() string
	// LangKnown mirrors mac_i18n_key.
	LangKnown func(text, key string) bool
	// The following are runtime-injected prop overrides (not in component.json).
	Preset       string
	TitleLang    string
	SubtitleLang string
	SectionID    string
}

// MangaHomeRowProps extracts the manga_home_row designer props (by / title /
// subtitle / num) from a JSON-shaped block. It is the page-tree -> typed-props
// bridge.
func MangaHomeRowProps(block map[string]any) mangahomerow.Props {
	props, _ := block["props"].(map[string]any)
	p := mangahomerow.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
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

// RenderMangaHomeRow renders one manga_home_row block (JSON-shaped) into w
// using the mangahomerow component. Props are read from block["props"] and
// merged with rt's runtime overrides; rt supplies the resolved manga list and
// resolvers. It performs no I/O beyond writing to w.
func RenderMangaHomeRow(w io.Writer, block map[string]any, rt MangaHomeRowRuntime) error {
	p := MangaHomeRowProps(block)
	p.Preset = rt.Preset
	p.TitleLang = rt.TitleLang
	p.SubtitleLang = rt.SubtitleLang
	p.SectionID = rt.SectionID
	return mangahomerow.Render(w, mangahomerow.Config{
		Props: p,
		Items: rt.Items,
		Resolvers: &mangahomerow.Resolvers{
			DetailURL:      rt.DetailURL,
			ImgURL:         rt.ImgURL,
			SerialTip:      rt.SerialTip,
			ChapterRemarks: rt.ChapterRemarks,
			MoreHref:       rt.MoreHref,
			LangKnown:      rt.LangKnown,
		},
	})
}

// FindMangaHomeRowBlock returns the first manga_home_row block in a page tree
// across all six regions. It returns nil when the page carries no
// manga_home_row block.
func FindMangaHomeRowBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "manga_home_row" {
				return b
			}
		}
	}
	return nil
}

// RenderMangaHomeRowPage renders the manga_home_row block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// manga_home_row block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without the row, not an error.
func RenderMangaHomeRowPage(w io.Writer, page map[string]any, rt MangaHomeRowRuntime) (bool, error) {
	block := FindMangaHomeRowBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMangaHomeRow(w, block, rt)
}
