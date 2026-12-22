package pagebuilder

import (
	"io"

	playslist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-plays_list-template-twig"
)

// This file is the pagebuilder runtime entry for the plays_list component
// (PB79). plays_list is a member block (palette: false) that renders the member
// play-record list (rows + count + clear + paging + empty state). Its template
// package already existed; this entry bridges the JSON-shaped block
// ({"component":"plays_list","props":{"show_clear":true}}) to the typed
// playslist component and passes the resolved play rows + paging + resolvers as
// runtime values.

// PlaysListRuntime carries the resolved play rows, paging and SSR resolvers the
// plays_list template delegates to.
type PlaysListRuntime struct {
	// Rows is the controller-assigned play-record list (u records).
	Rows []playslist.Row
	// Paging is the __PAGING__ object.
	Paging playslist.Paging
	// Path is maccms.path (the empty-state home href).
	Path string
	// ImgURL mirrors mac_url_img.
	ImgURL func(string) string
	// LazyPlaceholder mirrors mac_lazy_placeholder.
	LazyPlaceholder func() string
	// TypeCover mirrors mac_type_cover.
	TypeCover func(typeID int) *playslist.TypeCover
	// ModuleLabel mirrors mac_module_label(mid).
	ModuleLabel func(mid int) playslist.ModuleLabel
	// DayFmt mirrors mac_day.
	DayFmt func(unix int64) string
	// ISOFmt mirrors Twig |date('c').
	ISOFmt func(unix int64) string
}

// PlaysListProps extracts the plays_list designer prop (show_clear) from a
// JSON-shaped block.
func PlaysListProps(block map[string]any) playslist.Props {
	props, _ := block["props"].(map[string]any)
	p := playslist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["show_clear"]; ok {
		p.ShowClear = boolPtrValue(phpBool(v))
	}
	return p
}

// RenderPlaysList renders one plays_list block (JSON-shaped) into w using the
// playslist component. Props are read from block["props"]; rt supplies the
// resolved rows, paging and resolvers.
func RenderPlaysList(w io.Writer, block map[string]any, rt PlaysListRuntime) error {
	return playslist.Render(w, playslist.Config{
		Props:  PlaysListProps(block),
		Rows:   rt.Rows,
		Paging: rt.Paging,
		Path:   rt.Path,
		Resolvers: &playslist.Resolvers{
			ImgURL:          rt.ImgURL,
			LazyPlaceholder: rt.LazyPlaceholder,
			TypeCover:       rt.TypeCover,
			ModuleLabel:     rt.ModuleLabel,
			DayFmt:          rt.DayFmt,
			ISOFmt:          rt.ISOFmt,
		},
	})
}

// FindPlaysListBlock returns the first plays_list block in a page tree across
// all six regions.
func FindPlaysListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "plays_list" {
				return b
			}
		}
	}
	return nil
}

// RenderPlaysListPage renders the plays_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderPlaysListPage(w io.Writer, page map[string]any, rt PlaysListRuntime) (bool, error) {
	block := FindPlaysListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderPlaysList(w, block, rt)
}
