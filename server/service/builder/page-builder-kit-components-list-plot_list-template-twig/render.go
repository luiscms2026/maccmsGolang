package plotlist

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// cardView is one rendered plot card.
type cardView struct {
	Href  string
	Title string
	Thumb template.HTML // c.lazy_img output
	Badge template.HTML // episode_remarks output (empty when no remarks)
}

// view is the template data model.
type view struct {
	Cards  []cardView
	Paging template.HTML
	Empty  template.HTML
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// DetailURL mirrors mac_url_plot_detail(vo).
	DetailURL func(item Item) string
	// LazyImg renders the shared c.lazy_img(pic, name).
	LazyImg func(w io.Writer, pic, name string) error
	// EpisodeRemarks renders the shared episode_remarks partial.
	EpisodeRemarks func(w io.Writer, remarks string) error
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
	// Empty renders the shared empty_state partial (暂无分集剧情).
	Empty func(w io.Writer) error
}

// Config is the full render input for plot_list.
type Config struct {
	Props     Props      `json:"props"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the plot_list template into w for cfg. It mirrors the v11
// template: the card grid (thumb + badge + title) renders when there are items,
// followed by the paging partial (use_paging); otherwise the empty_state
// partial renders. Every dynamic value is escaped contextually by html/template;
// the lazy-img / episode-remarks / paging / empty partials are injected as safe
// HTML. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()

	if len(cfg.Items) == 0 {
		return tmpl.Execute(w, view{Empty: renderEmpty(cfg.Resolvers)})
	}

	cards := make([]cardView, 0, len(cfg.Items))
	for _, it := range cfg.Items {
		cards = append(cards, buildCard(cfg, it))
	}

	var pagingHTML template.HTML
	if usePaging(p) {
		pagingHTML = renderPaging(cfg.Resolvers)
	}

	return tmpl.Execute(w, view{Cards: cards, Paging: pagingHTML})
}

func buildCard(cfg Config, it Item) cardView {
	cv := cardView{Title: it.VodName}
	if cfg.Resolvers != nil && cfg.Resolvers.DetailURL != nil {
		cv.Href = cfg.Resolvers.DetailURL(it)
	}
	cv.Thumb = renderLazyImg(cfg.Resolvers, it.VodPic, it.VodName)
	if it.VodRemarks != "" {
		cv.Badge = renderRemarks(cfg.Resolvers, it.VodRemarks)
	}
	return cv
}

func renderLazyImg(r *Resolvers, pic, name string) template.HTML {
	if r == nil || r.LazyImg == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.LazyImg(&buf, pic, name); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderRemarks(r *Resolvers, remarks string) template.HTML {
	if r == nil || r.EpisodeRemarks == nil {
		return template.HTML(template.HTMLEscapeString(remarks))
	}
	var buf bytes.Buffer
	if err := r.EpisodeRemarks(&buf, remarks); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderPaging(r *Resolvers) template.HTML {
	if r == nil || r.Paging == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Paging(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderEmpty(r *Resolvers) template.HTML {
	if r == nil || r.Empty == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Empty(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
