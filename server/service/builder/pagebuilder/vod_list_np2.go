package pagebuilder

import (
	"io"

	vodlistnp2 "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-vod_list_np2-template-twig"
)

// This file is the pagebuilder runtime entry for the vod_list_np2 component
// (PB65). vod_list_np2 is a palette-visible list block that renders the
// np2-theme 热门推荐 row. This entry bridges the JSON-shaped block
// ({"component":"vod_list_np2","props":{"num":12,...}}) to the typed vodlistnp2
// component and passes the resolved videos + resolvers as runtime values.

// VodListNp2Runtime carries the resolved context and SSR resolvers the
// vod_list_np2 template delegates to.
type VodListNp2Runtime struct {
	// Context is the current category id.
	Context vodlistnp2.Context
	// Items is the already-fetched video list (mac_vod).
	Items []vodlistnp2.Item
	// TitleLang is the runtime i18n key override.
	TitleLang string
	// TopTypes resolves mac_top_types(1, 24).
	TopTypes func() []vodlistnp2.TypeItem
	// TypeURL mirrors mac_url_type(t, flag).
	TypeURL func(t vodlistnp2.TypeItem, flag string) string
	// URL mirrors mac_url(route).
	URL func(route string) string
	// ClickURL mirrors mac_url_vod_click(vo).
	ClickURL func(item vodlistnp2.Item) string
	// ImgURL mirrors mac_url_img(pic).
	ImgURL func(pic string) string
	// FriendDate mirrors mac_friend_date(vod_time).
	FriendDate func(ts int) string
	// PayTag renders the shared vod_paytag partial.
	PayTag func(w io.Writer, item vodlistnp2.Item) error
	// LangKnown mirrors mac_i18n_key.
	LangKnown func(text, key string) bool
}

// VodListNp2Props extracts the vod_list_np2 designer props from a JSON-shaped
// block.
func VodListNp2Props(block map[string]any) vodlistnp2.Props {
	props, _ := block["props"].(map[string]any)
	p := vodlistnp2.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_mode"]; ok {
		p.TitleMode = stringOf(v)
	}
	if v, ok := props["icon"]; ok {
		p.Icon = stringOf(v)
	}
	if v, ok := props["layout"]; ok {
		p.Layout = stringOf(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["order"]; ok {
		p.Order = stringOf(v)
	}
	if v, ok := props["type_pick"]; ok {
		p.TypePick = stringOf(v)
	}
	if v, ok := props["type"]; ok {
		p.Type = v
	}
	if v, ok := props["top_types_index"]; ok {
		p.TopTypesIndex = phpIntCast(v)
	}
	if v, ok := props["show_shuffle"]; ok {
		p.ShowShuffle = phpBool(v)
	}
	if v, ok := props["show_more"]; ok {
		p.ShowMore = phpBool(v)
	}
	return p
}

// RenderVodListNp2 renders one vod_list_np2 block (JSON-shaped) into w using
// the vodlistnp2 component. Props are read from block["props"]; rt supplies the
// resolved videos and resolvers.
func RenderVodListNp2(w io.Writer, block map[string]any, rt VodListNp2Runtime) error {
	return vodlistnp2.Render(w, vodlistnp2.Config{
		Props:     VodListNp2Props(block),
		Context:   rt.Context,
		Items:     rt.Items,
		TitleLang: rt.TitleLang,
		Resolvers: &vodlistnp2.Resolvers{
			TopTypes:   rt.TopTypes,
			TypeURL:    rt.TypeURL,
			URL:        rt.URL,
			ClickURL:   rt.ClickURL,
			ImgURL:     rt.ImgURL,
			FriendDate: rt.FriendDate,
			PayTag:     rt.PayTag,
			LangKnown:  rt.LangKnown,
		},
	})
}

// FindVodListNp2Block returns the first vod_list_np2 block in a page tree
// across all six regions.
func FindVodListNp2Block(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "vod_list_np2" {
				return b
			}
		}
	}
	return nil
}

// RenderVodListNp2Page renders the vod_list_np2 block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderVodListNp2Page(w io.Writer, page map[string]any, rt VodListNp2Runtime) (bool, error) {
	block := FindVodListNp2Block(page)
	if block == nil {
		return false, nil
	}
	return true, RenderVodListNp2(w, block, rt)
}
