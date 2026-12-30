package pagebuilder

import (
	"io"

	mangadetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-manga_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the manga_detail component
// (PB31). manga_detail is a detail block (palette: false) placed by the scaffold
// for manga detail pages; it reads the current manga object (obj.*) and the
// chapter list, and delegates the cover/image/play resolution to the SSR bridge.
// This entry bridges the JSON-shaped block ({"component":"manga_detail",
// "props":{show_chapters,show_intro,card,ratio}}) to the typed mangadetail
// component and passes the resolved runtime context as runtime values.

// MangaDetailRuntime carries the resolved runtime context and SSR bridges the
// manga_detail template delegates to.
type MangaDetailRuntime struct {
	// Manga is the current manga detail object (obj.*); ID 0 renders nothing.
	Manga mangadetail.Manga
	// HomePath is maccms.path (home breadcrumb href); empty -> "/".
	HomePath string
	// MangaIndexURL is mac_url('manga/index'); empty -> "/manga".
	MangaIndexURL string
	// TypeURL is mac_url_type(obj.type).
	TypeURL string
	// ModuleLabel is mac_module_label(12); empty -> {"漫画","string_manga"}.
	ModuleLabel mangadetail.ModuleLabel
	// FavID / LikeID / LikeCount are the user-interaction state.
	FavID     int
	LikeID    int
	LikeCount int64
	// PathTpl is maccms.path_tpl (theme asset base for the play icon).
	PathTpl string
	// Ads carries the three pre-rendered theme_ads slots (icon1/all/banner1).
	Ads mangadetail.Ads
	// Cover resolves mac_type_cover(type_id); nil uses card/ratio props.
	Cover func(typeID int) *mangadetail.TypeCover
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// PlayURL resolves mac_url_manga_play(obj, {sid,nid}); nil uses the default.
	PlayURL func(sid, nid int) string
}

// MangaDetailProps extracts the manga_detail designer props (show_chapters /
// show_intro / card / ratio) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast semantics
// and the card enum is validated.
func MangaDetailProps(block map[string]any) (mangadetail.Props, error) {
	props, _ := block["props"].(map[string]any)
	return mangaDetailPropsFromMap(props)
}

func mangaDetailPropsFromMap(props map[string]any) (mangadetail.Props, error) {
	var p mangadetail.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["show_chapters"]; ok {
		p.ShowChapters = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = boolPtrValue(phpBool(v))
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// RenderMangaDetail renders one manga_detail block (JSON-shaped) into w using
// the mangadetail component. Props are read from block["props"]; rt supplies
// the resolved context. It performs no I/O beyond writing to w.
func RenderMangaDetail(w io.Writer, block map[string]any, rt MangaDetailRuntime) error {
	props, err := MangaDetailProps(block)
	if err != nil {
		return err
	}
	return mangadetail.Render(w, mangadetail.Config{
		Props:         props,
		Manga:         rt.Manga,
		HomePath:      rt.HomePath,
		MangaIndexURL: rt.MangaIndexURL,
		TypeURL:       rt.TypeURL,
		ModuleLabel:   rt.ModuleLabel,
		FavID:         rt.FavID,
		LikeID:        rt.LikeID,
		LikeCount:     rt.LikeCount,
		PathTpl:       rt.PathTpl,
		Ads:           rt.Ads,
		Resolvers: &mangadetail.Resolvers{
			Cover:   rt.Cover,
			ImgURL:  rt.ImgURL,
			PlayURL: rt.PlayURL,
		},
	})
}

// FindMangaDetailBlock returns the first manga_detail block in a page tree
// across all six regions (the scaffold places it in the manga detail content).
// It returns nil when the page carries no manga_detail block.
func FindMangaDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "manga_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderMangaDetailPage renders the manga_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// manga_detail block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a manga detail, not an error.
func RenderMangaDetailPage(w io.Writer, page map[string]any, rt MangaDetailRuntime) (bool, error) {
	block := FindMangaDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMangaDetail(w, block, rt)
}
