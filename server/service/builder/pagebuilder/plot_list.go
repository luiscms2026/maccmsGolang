package pagebuilder

import (
	"io"

	plotlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-plot_list-template-twig"
)

// This file is the pagebuilder runtime entry for the plot_list component
// (PB60). plot_list is a list block (palette: false) that renders a grid of
// plot cards. This entry bridges the JSON-shaped block ({"component":
// "plot_list","props":{"num":30,...}}) to the typed plotlist component and
// passes the resolved plot rows + resolvers as runtime values.

// PlotListRuntime carries the resolved plot rows and SSR resolvers the
// plot_list template delegates to.
type PlotListRuntime struct {
	// Items is the already-fetched plot list (mac_vod).
	Items []plotlist.Item
	// DetailURL resolves mac_url_plot_detail(vo).
	DetailURL func(item plotlist.Item) string
	// LazyImg renders the shared c.lazy_img(pic, name).
	LazyImg func(w io.Writer, pic, name string) error
	// EpisodeRemarks renders the shared episode_remarks partial.
	EpisodeRemarks func(w io.Writer, remarks string) error
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
	// Empty renders the shared empty_state partial.
	Empty func(w io.Writer) error
}

// PlotListProps extracts the plot_list designer props (num / paging / pageurl)
// from a JSON-shaped block.
func PlotListProps(block map[string]any) plotlist.Props {
	props, _ := block["props"].(map[string]any)
	p := plotlist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["paging"]; ok {
		p.Paging = boolPtrValue(phpBool(v))
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	return p
}

// RenderPlotList renders one plot_list block (JSON-shaped) into w using the
// plotlist component. Props are read from block["props"]; rt supplies the
// resolved plot rows and resolvers.
func RenderPlotList(w io.Writer, block map[string]any, rt PlotListRuntime) error {
	return plotlist.Render(w, plotlist.Config{
		Props: PlotListProps(block),
		Items: rt.Items,
		Resolvers: &plotlist.Resolvers{
			DetailURL:      rt.DetailURL,
			LazyImg:        rt.LazyImg,
			EpisodeRemarks: rt.EpisodeRemarks,
			Paging:         rt.Paging,
			Empty:          rt.Empty,
		},
	})
}

// FindPlotListBlock returns the first plot_list block in a page tree across all
// six regions.
func FindPlotListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "plot_list" {
				return b
			}
		}
	}
	return nil
}

// RenderPlotListPage renders the plot_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderPlotListPage(w io.Writer, page map[string]any, rt PlotListRuntime) (bool, error) {
	block := FindPlotListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderPlotList(w, block, rt)
}
