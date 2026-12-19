package plotdetail

import (
	"embed"
	"html/template"
	"io"
	"sort"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the plot_detail template. Every dynamic value is escaped
// contextually by html/template (the cover alt in attribute context, the cover
// data-original/src in attribute context, the episode name/title/detail in
// text context, and the per-page plot URLs in URL context), so a hostile
// vod_name, episode name or summary cannot inject markup.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// coverView is the resolved lazy cover image (the c.lazy_img output shape).
type coverView struct {
	// DataOriginal is the resolved cover URL (mac_url_img(vod_pic)).
	DataOriginal string
	// Placeholder is the src= lazy placeholder (mac_lazy_placeholder()).
	Placeholder string
	// Alt is the cover alt text (vod_name).
	Alt string
}

// epView is one episode-picker link.
type epView struct {
	URL    string // mac_url_plot_detail(obj, {page: k})
	Name   string // ep.name|default(k)
	Active bool   // k == page
}

// view is the fully-resolved template data model.
type view struct {
	Cover coverView

	// CurName / CurDetail are the current episode's name and summary (from
	// plots[page] falling back to plots[1]); empty values render the
	// data-lang fallbacks.
	CurName   string
	CurDetail string

	HasPrev bool
	HasNext bool
	PrevURL string
	NextURL string

	HasPlots bool
	Eps      []epView
}

// Render executes the plot_detail template into w for cfg. It mirrors the v11
// template: param.page < 1 clamps to 1, the current episode resolves
// plots[page] → plots[1] → empty, the prev/next buttons follow key existence,
// and the episode picker iterates keys ascending. It performs no I/O beyond
// writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `param.page|default(1)` + clamp and the always-resolved
// mac_url_img / mac_lazy_placeholder / mac_url_plot_detail calls.
func normalizeConfig(cfg Config) Config {
	if cfg.Context.Page < 1 {
		cfg.Context.Page = 1
	}
	if cfg.LazyPlaceholder == "" {
		cfg.LazyPlaceholder = DefaultLazyPlaceholder
	}
	if cfg.ImgURL == nil {
		cfg.ImgURL = func(s string) string { return s }
	}
	if cfg.PlotURL == nil {
		cfg.PlotURL = DefaultPlotURL
	}
	return cfg
}

// resolveImage mirrors mac_url_img for the lazy cover: trim, empty → "", then
// hand the value to the resolver (ImgURL); a nil resolver returns the trimmed
// value unchanged.
func resolveImage(src string, imgURL func(string) string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if imgURL != nil {
		return imgURL(src)
	}
	return src
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	page := cfg.Context.Page
	plots := cfg.Plots

	cur, ok := plots[page]
	if !ok {
		cur, ok = plots[1]
		if !ok {
			cur = Plot{}
		}
	}

	v := view{
		Cover: coverView{
			DataOriginal: resolveImage(cfg.Context.VodPic, cfg.ImgURL),
			Placeholder:  cfg.LazyPlaceholder,
			Alt:          cfg.Context.VodName,
		},
		CurName:   cur.Name,
		CurDetail: cur.Detail,
	}

	if _, ok := plots[page-1]; ok {
		v.HasPrev = true
		v.PrevURL = cfg.PlotURL(cfg.Context.VodID, page-1)
	}
	if _, ok := plots[page+1]; ok {
		v.HasNext = true
		v.NextURL = cfg.PlotURL(cfg.Context.VodID, page+1)
	}

	v.HasPlots = len(plots) > 0
	if v.HasPlots {
		keys := make([]int, 0, len(plots))
		for k := range plots {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		v.Eps = make([]epView, 0, len(keys))
		for _, k := range keys {
			ep := plots[k]
			name := ep.Name
			if name == "" {
				name = strconv.Itoa(k)
			}
			v.Eps = append(v.Eps, epView{
				URL:    cfg.PlotURL(cfg.Context.VodID, k),
				Name:   name,
				Active: k == page,
			})
		}
	}
	return v
}
