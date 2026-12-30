package pagebuilder

import (
	"io"

	favslisttemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-favs_list-template-twig"
)

// This file is the pagebuilder runtime entry for the favs_list component
// (PB71). favs_list is a member block (palette: false) that renders the member
// favourites list (rows + count + clear + paging + empty state). Its template
// package already existed; this entry bridges the JSON-shaped block
// ({"component":"favs_list"}) to the typed favslisttemplate component and
// passes the resolved fav rows + paging + resolvers as runtime values.
// favs_list has no designer props.

// FavsListRuntime carries the resolved fav rows, paging and SSR resolvers the
// favs_list template delegates to.
type FavsListRuntime struct {
	// Rows is the controller-assigned fav list (u records).
	Rows []favslisttemplate.Row
	// Paging is the __PAGING__ object.
	Paging favslisttemplate.Paging
	// Path is maccms.path (the empty-state home href).
	Path string
	// ImgURL mirrors mac_url_img.
	ImgURL func(string) string
	// LazyPlaceholder mirrors mac_lazy_placeholder.
	LazyPlaceholder func() string
	// TypeCover mirrors mac_type_cover.
	TypeCover func(typeID int) *favslisttemplate.TypeCover
	// ModuleLabel mirrors mac_module_label(mid).
	ModuleLabel func(mid int) favslisttemplate.ModuleLabel
	// DayFmt mirrors mac_day.
	DayFmt func(unix int64) string
	// ISOFmt mirrors Twig |date('c').
	ISOFmt func(unix int64) string
}

// RenderFavsList renders one favs_list block (JSON-shaped) into w using the
// favslisttemplate component. The block has no designer props; rt supplies the
// resolved rows, paging and resolvers. It performs no I/O beyond writing to w.
func RenderFavsList(w io.Writer, block map[string]any, rt FavsListRuntime) error {
	return favslisttemplate.Render(w, favslisttemplate.Config{
		Props:  favslisttemplate.DefaultProps(),
		Rows:   rt.Rows,
		Paging: rt.Paging,
		Path:   rt.Path,
		Resolvers: &favslisttemplate.Resolvers{
			ImgURL:          rt.ImgURL,
			LazyPlaceholder: rt.LazyPlaceholder,
			TypeCover:       rt.TypeCover,
			ModuleLabel:     rt.ModuleLabel,
			DayFmt:          rt.DayFmt,
			ISOFmt:          rt.ISOFmt,
		},
	})
}

// FindFavsListBlock returns the first favs_list block in a page tree across all
// six regions.
func FindFavsListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "favs_list" {
				return b
			}
		}
	}
	return nil
}

// RenderFavsListPage renders the favs_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderFavsListPage(w io.Writer, page map[string]any, rt FavsListRuntime) (bool, error) {
	block := FindFavsListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderFavsList(w, block, rt)
}
