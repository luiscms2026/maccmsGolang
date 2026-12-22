package pagebuilder

import (
	"io"

	voddetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-vod_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the vod_detail component
// (PB37). vod_detail is a detail block (palette: false) placed by the scaffold
// for vod detail pages; it reads the current vod object (obj.*) and the play/
// down lists, and delegates the cover/play/ads/comment/i18n to the SSR bridge.
// This entry bridges the JSON-shaped block ({"component":"vod_detail",
// "props":{show_intro,card,ratio}}) to the typed voddetail component and passes
// the resolved runtime context as runtime values.

// VodDetailRuntime carries the resolved runtime context and SSR resolvers the
// vod_detail template delegates to.
type VodDetailRuntime struct {
	// Context is the current vod detail object (obj.*); VodID 0 renders nothing.
	Context voddetail.Context
	// PlayList / DownList are the resolved play/down source groups.
	PlayList []voddetail.EpisodeGroup
	DownList []voddetail.EpisodeGroup
	// Path / PathTpl are maccms.path / maccms.path_tpl.
	Path    string
	PathTpl string
	// CoverURL / TypeURL / PlayURL are the resolved mac_url_img / mac_url_type /
	// mac_url_vod_play values.
	CoverURL string
	TypeURL  string
	PlayURL  string
	// FavID / LikeID / LikeCount are the user-interaction state.
	FavID     int64
	LikeID    int64
	LikeCount int64
	// CommentMid / CommentCSRF feed the comment block.
	CommentMid  int
	CommentCSRF string
	// TypeCover resolves mac_type_cover(type_id); nil uses card/ratio props.
	TypeCover voddetail.CoverResolver
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// DateFmt mirrors the date('Y-m-d') filter; nil uses UTC.
	DateFmt func(unix int64) string
	// LangKnown reports whether the i18n key is known (mac_i18n_key).
	LangKnown func(label, lang string) bool
	// PlayURLFor mirrors mac_url_vod_play(obj, {sid,nid}).
	PlayURLFor func(sid, nid int) string
	// Ads renders the theme_ads slot (all/banner1/vod_w).
	Ads func(slot string) string
	// Comment renders the shared comment_block partial.
	Comment func(mid, rid int, csrf string) string
}

// VodDetailProps extracts the vod_detail designer props (show_intro / card /
// ratio) from a JSON-shaped block. It is the page-tree -> typed-props bridge;
// it starts from the component defaults and overrides the present keys.
func VodDetailProps(block map[string]any) voddetail.Props {
	props, _ := block["props"].(map[string]any)
	return vodDetailPropsFromMap(props)
}

func vodDetailPropsFromMap(props map[string]any) voddetail.Props {
	p := voddetail.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = phpBool(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	return p
}

// RenderVodDetail renders one vod_detail block (JSON-shaped) into w using the
// voddetail component. Props are read from block["props"]; rt supplies the
// resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderVodDetail(w io.Writer, block map[string]any, rt VodDetailRuntime) error {
	return voddetail.Render(w, voddetail.Config{
		Props:       VodDetailProps(block),
		Context:     rt.Context,
		PlayList:    rt.PlayList,
		DownList:    rt.DownList,
		Path:        rt.Path,
		PathTpl:     rt.PathTpl,
		CoverURL:    rt.CoverURL,
		TypeURL:     rt.TypeURL,
		PlayURL:     rt.PlayURL,
		FavID:       rt.FavID,
		LikeID:      rt.LikeID,
		LikeCount:   rt.LikeCount,
		CommentMid:  rt.CommentMid,
		CommentCSRF: rt.CommentCSRF,
		Resolvers: &voddetail.Resolvers{
			TypeCover:  rt.TypeCover,
			ImgURL:     rt.ImgURL,
			DateFmt:    rt.DateFmt,
			LangKnown:  rt.LangKnown,
			PlayURLFor: rt.PlayURLFor,
			Ads:        rt.Ads,
			Comment:    rt.Comment,
		},
	})
}

// FindVodDetailBlock returns the first vod_detail block in a page tree across
// all six regions (the scaffold places it in the vod detail content). It
// returns nil when the page carries no vod_detail block.
func FindVodDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "vod_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderVodDetailPage renders the vod_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// vod_detail block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a vod detail, not an error.
func RenderVodDetailPage(w io.Writer, page map[string]any, rt VodDetailRuntime) (bool, error) {
	block := FindVodDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderVodDetail(w, block, rt)
}
