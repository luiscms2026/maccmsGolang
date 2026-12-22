package pagebuilder

import (
	"io"

	cinemadetailstage "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-cinema_detail_stage-template-twig"
)

// This file is the pagebuilder runtime entry for the cinema_detail_stage
// component (PB30). cinema_detail_stage is a detail hero block (palette: false)
// with no designer props (component.json "props": {}); it reads the vod detail
// object (obj.*) and renders the cinema hero + sticky tab bar. This entry
// bridges the JSON-shaped block ({"component":"cinema_detail_stage"}) to the
// typed cinemadetailstage component and passes the resolved vod object + URLs
// as runtime values.

// CinemaDetailStageRuntime carries the resolved vod detail object and the
// resolved URLs the cinema_detail_stage template reads.
type CinemaDetailStageRuntime struct {
	// Obj is the vod detail object (obj.*); VODID 0 renders nothing.
	Obj cinemadetailstage.Detail
	// CoverURL is mac_url_img(obj.vod_pic).
	CoverURL string
	// TypeURL is mac_url_type(obj.type).
	TypeURL string
	// PlayURL is mac_url_vod_play(obj, 'first'); empty means no play source.
	PlayURL string
	// HomeURL is maccms.path (breadcrumb home href); empty falls back to "/".
	HomeURL string
}

// RenderCinemaDetailStage renders one cinema_detail_stage block (JSON-shaped)
// into w using the cinemadetailstage component. The block has no designer
// props (component.json "props": {}); rt supplies the resolved vod object and
// URLs. It performs no I/O beyond writing to w.
func RenderCinemaDetailStage(w io.Writer, block map[string]any, rt CinemaDetailStageRuntime) error {
	return cinemadetailstage.Render(w, cinemadetailstage.Config{
		Obj:      rt.Obj,
		CoverURL: rt.CoverURL,
		TypeURL:  rt.TypeURL,
		PlayURL:  rt.PlayURL,
		HomeURL:  rt.HomeURL,
	})
}

// FindCinemaDetailStageBlock returns the first cinema_detail_stage block in a
// page tree across all six regions. It returns nil when the page carries no
// cinema_detail_stage block.
func FindCinemaDetailStageBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "cinema_detail_stage" {
				return b
			}
		}
	}
	return nil
}

// RenderCinemaDetailStagePage renders the cinema_detail_stage block of a page
// tree (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a cinema_detail_stage block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without a cinema stage, not an
// error.
func RenderCinemaDetailStagePage(w io.Writer, page map[string]any, rt CinemaDetailStageRuntime) (bool, error) {
	block := FindCinemaDetailStageBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderCinemaDetailStage(w, block, rt)
}
