package pagebuilder

import (
	"io"

	voddown "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-vod_down-template-twig"
)

// This file is the pagebuilder runtime entry for the vod_down component (PB38).
// vod_down is a detail/play block (palette: false) with a single show_intro
// prop; it reads the vod download list + popedom permission and renders the
// download panel / gate. This entry bridges the JSON-shaped block
// ({"component":"vod_down","props":{show_intro}}) to the typed voddown component
// and passes the resolved runtime context as runtime values.

// VodDownRuntime carries the resolved runtime context and SSR bridges the
// vod_down template delegates to.
type VodDownRuntime struct {
	// Popedom is the download permission (code <= 1 = allowed, > 1 = gate).
	Popedom voddown.Popedom
	// Vod is the vod detail object (obj.vod_down_list/pic/name/content/blurb).
	Vod voddown.Vod
	// Placeholder is mac_lazy_placeholder(); empty uses the kit default.
	Placeholder string
	// DetailURL is mac_url_vod_detail(obj), the empty-state "返回详情" target.
	DetailURL string
	// ImgURL resolves mac_url_img; nil passes the raw path through.
	ImgURL func(string) string
}

// VodDownProps extracts the vod_down designer prop (show_intro) from a
// JSON-shaped block. It is the page-tree -> typed-props bridge.
func VodDownProps(block map[string]any) voddown.Props {
	props, _ := block["props"].(map[string]any)
	return vodDownPropsFromMap(props)
}

func vodDownPropsFromMap(props map[string]any) voddown.Props {
	var p voddown.Props
	if props == nil {
		return p
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = boolPtrValue(phpBool(v))
	}
	return p
}

// RenderVodDown renders one vod_down block (JSON-shaped) into w using the
// voddown component. Props are read from block["props"]; rt supplies the
// resolved context. It performs no I/O beyond writing to w.
func RenderVodDown(w io.Writer, block map[string]any, rt VodDownRuntime) error {
	return voddown.Render(w, voddown.Config{
		Props:       VodDownProps(block),
		Popedom:     rt.Popedom,
		Vod:         rt.Vod,
		Placeholder: rt.Placeholder,
		DetailURL:   rt.DetailURL,
		ImgURL:      rt.ImgURL,
	})
}

// FindVodDownBlock returns the first vod_down block in a page tree across all
// six regions. It returns nil when the page carries no vod_down block.
func FindVodDownBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "vod_down" {
				return b
			}
		}
	}
	return nil
}

// RenderVodDownPage renders the vod_down block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// vod_down block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without a download panel, not an error.
func RenderVodDownPage(w io.Writer, page map[string]any, rt VodDownRuntime) (bool, error) {
	block := FindVodDownBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderVodDown(w, block, rt)
}
