package pagebuilder

import (
	"io"

	novelhomezone "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_home_zone-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_home_zone component
// (PB58). novel_home_zone is a list block (palette: false, palette_inject: true)
// that renders the home novel category zone. This entry bridges the JSON-shaped
// block ({"component":"novel_home_zone","props":{"type_num":4,...}}) to the
// typed novelhomezone component and passes the resolved category groups +
// resolvers as runtime values.

// NovelHomeZoneRuntime carries the resolved category groups and SSR resolvers
// the novel_home_zone template delegates to.
type NovelHomeZoneRuntime struct {
	// Groups is the already-resolved per-category groups (cover/text).
	Groups []novelhomezone.Group
	// SecHead renders the shared sec_head partial.
	SecHead func(w io.Writer, title, lang, moreURL string) error
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *novelhomezone.TypeCover
	// CoverClasses / CoverStyle mirror pb_cover_classes/style.
	CoverClasses func(card, ratio string) string
	CoverStyle   func(card, ratio string) string
	// Card renders the shared art_book_card partial.
	Card func(w io.Writer, item novelhomezone.Item) error
	// TextCols renders the shared novel_home_zone_text_cols partial.
	TextCols func(w io.Writer, items []novelhomezone.Item, colNum int) error
	// The following are runtime-injected prop overrides.
	Title    string
	TitleKey string
	MoreURL  string
	ColNum   int
}

// NovelHomeZoneProps extracts the novel_home_zone designer props (type_num /
// row_num / by) from a JSON-shaped block.
func NovelHomeZoneProps(block map[string]any) novelhomezone.Props {
	props, _ := block["props"].(map[string]any)
	p := novelhomezone.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["type_num"]; ok {
		p.TypeNum = phpIntCast(v)
	}
	if v, ok := props["row_num"]; ok {
		p.RowNum = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	return p
}

// RenderNovelHomeZone renders one novel_home_zone block (JSON-shaped) into w
// using the novelhomezone component. Props are read from block["props"] and
// merged with rt's runtime overrides; rt supplies the resolved groups and
// resolvers.
func RenderNovelHomeZone(w io.Writer, block map[string]any, rt NovelHomeZoneRuntime) error {
	p := NovelHomeZoneProps(block)
	p.Title = rt.Title
	p.TitleKey = rt.TitleKey
	p.MoreURL = rt.MoreURL
	p.ColNum = rt.ColNum
	return novelhomezone.Render(w, novelhomezone.Config{
		Props:  p,
		Groups: rt.Groups,
		Resolvers: &novelhomezone.Resolvers{
			SecHead:      rt.SecHead,
			TypeCover:    rt.TypeCover,
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			TextCols:     rt.TextCols,
		},
	})
}

// FindNovelHomeZoneBlock returns the first novel_home_zone block in a page tree
// across all six regions.
func FindNovelHomeZoneBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_home_zone" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelHomeZonePage renders the novel_home_zone block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderNovelHomeZonePage(w io.Writer, page map[string]any, rt NovelHomeZoneRuntime) (bool, error) {
	block := FindNovelHomeZoneBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelHomeZone(w, block, rt)
}
