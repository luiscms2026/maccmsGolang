package plotdetail

import "fmt"

// Props is the typed plot_detail props. The v11 component.json declares an
// empty props object and the template reads no props at all (only obj.* and
// param.page), so this is an empty struct kept for symmetry with the other
// components and the pagebuilder sanitizer contract.
type Props struct{}

// DefaultProps returns the component.json props defaults (empty).
func DefaultProps() Props { return Props{} }

// Validate performs a strict schema check on the designer-facing props. There
// are none, so it always succeeds.
func (Props) Validate() error { return nil }

// Context mirrors the runtime content object (obj.*) and request (param.*)
// the v11 template reads.
type Context struct {
	// VodID is obj.vod_id, used by mac_url_plot_detail to build
	// /plot/{vod_id}?page=N.
	VodID int `json:"vod_id,omitempty"`
	// VodPic is obj.vod_pic (the cover image path, resolved by ImgURL).
	VodPic string `json:"vod_pic,omitempty"`
	// VodName is obj.vod_name (the cover alt text and link title).
	VodName string `json:"vod_name,omitempty"`
	// Page is param.page (the current plot page; < 1 clamps to 1).
	Page int `json:"page,omitempty"`
}

// Plot is one vod_plot_list entry ({name, detail}).
type Plot struct {
	// Name is the episode name; empty falls back to the page number in the
	// episode picker (ep.name|default(k)).
	Name string `json:"name,omitempty"`
	// Detail is the episode summary (cur.detail).
	Detail string `json:"detail,omitempty"`
}

// Config is the full render input for plot_detail: the (empty) designer props,
// the runtime vod object + request page, the plot list keyed by 1-based page
// number, and the resolvers for the lazy cover image / placeholder and the
// per-page plot URL. The resolvers are SSR/theme layer concerns; nil falls back
// to the kit defaults (see render.go).
type Config struct {
	Props   Props        `json:"props"`
	Context Context      `json:"context"`
	Plots   map[int]Plot `json:"plots,omitempty"`

	// LazyPlaceholder is the mac_lazy_placeholder() value (the src= of the
	// lazy cover); empty defaults to DefaultLazyPlaceholder.
	LazyPlaceholder string `json:"lazy_placeholder,omitempty"`

	// ImgURL is the mac_url_img equivalent: the SSR/theme layer resolves the
	// cover path (vod_pic) to a full URL. nil returns the trimmed value
	// unchanged. It is not part of the JSON contract.
	ImgURL func(string) string `json:"-"`

	// PlotURL is the mac_url_plot_detail equivalent: it maps a vod id and a
	// page number to the plot detail URL. nil uses DefaultPlotURL. It is not
	// part of the JSON contract.
	PlotURL func(vodID, page int) string `json:"-"`
}

// DefaultLazyPlaceholder is the kit default cover placeholder, mirroring the
// v11 mac_lazy_placeholder() fallback
// `<path_tpl>/page-builder-components/_shared/img/cover-fallback.svg` with
// path_tpl "/".
const DefaultLazyPlaceholder = "/page-builder-components/_shared/img/cover-fallback.svg"

// DefaultPlotURL mirrors the v11 mac_url_plot_detail result for a vod id and a
// 1-based page number: "/plot/{vod_id}" with "?page=N" appended only when N is
// not 1 (V10UrlBuilder::clean drops page=1).
func DefaultPlotURL(vodID, page int) string {
	if page <= 1 {
		return fmt.Sprintf("/plot/%d", vodID)
	}
	return fmt.Sprintf("/plot/%d?page=%d", vodID, page)
}

// DefaultConfig returns the kit defaults: empty props, a bare context (page 1),
// no plots, the default lazy placeholder and the default resolvers.
func DefaultConfig() Config {
	return Config{
		Props:           DefaultProps(),
		Context:         Context{Page: 1},
		Plots:           nil,
		LazyPlaceholder: DefaultLazyPlaceholder,
	}
}
