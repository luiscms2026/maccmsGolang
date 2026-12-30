package pagebuilder

import (
	"io"

	plotdetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-plot_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the plot_detail component
// (PB34). plot_detail is a detail block (palette: false) with no designer props
// (component.json "props": {}); it reads the vod plot list (obj.vod_plot_list)
// and the request page, and renders the episode plot reader. This entry bridges
// the JSON-shaped block ({"component":"plot_detail"}) to the typed plotdetail
// component and passes the resolved context + plots + resolvers as runtime
// values.

// PlotDetailRuntime carries the resolved context, plot list and SSR resolvers
// the plot_detail template reads.
type PlotDetailRuntime struct {
	// Context is the runtime vod object + request page (obj.vod_id/vod_pic/
	// vod_name + param.page).
	Context plotdetail.Context
	// Plots is obj.vod_plot_list, keyed by 1-based page number.
	Plots map[int]plotdetail.Plot
	// LazyPlaceholder is mac_lazy_placeholder(); empty uses the kit default.
	LazyPlaceholder string
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// PlotURL resolves mac_url_plot_detail(obj, {page}); nil uses the default
	// "/plot/{id}?page=N".
	PlotURL func(vodID, page int) string
}

// RenderPlotDetail renders one plot_detail block (JSON-shaped) into w using the
// plotdetail component. The block has no designer props (component.json
// "props": {}); rt supplies the resolved context, plots and resolvers. It
// performs no I/O beyond writing to w.
func RenderPlotDetail(w io.Writer, block map[string]any, rt PlotDetailRuntime) error {
	return plotdetail.Render(w, plotdetail.Config{
		Props:           plotdetail.Props{},
		Context:         rt.Context,
		Plots:           rt.Plots,
		LazyPlaceholder: rt.LazyPlaceholder,
		ImgURL:          rt.ImgURL,
		PlotURL:         rt.PlotURL,
	})
}

// FindPlotDetailBlock returns the first plot_detail block in a page tree across
// all six regions. It returns nil when the page carries no plot_detail block.
func FindPlotDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "plot_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderPlotDetailPage renders the plot_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// plot_detail block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a plot reader, not an error.
func RenderPlotDetailPage(w io.Writer, page map[string]any, rt PlotDetailRuntime) (bool, error) {
	block := FindPlotDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderPlotDetail(w, block, rt)
}
