package novelhomedock

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model.
type view struct {
	CatURL string
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// CatURL is the resolved 分类 href (mac_top_types → mac_url_type / mac_url).
	CatURL func() string
}

// Config is the full render input for novel_home_dock.
type Config struct {
	Props     Props      `json:"props"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the novel_home_dock template into w for cfg. It mirrors the
// v11 template: the 排行榜 card (anchor #nv-rank) and the 分类 card (resolved
// href). It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	catURL := ""
	if cfg.Resolvers != nil && cfg.Resolvers.CatURL != nil {
		catURL = cfg.Resolvers.CatURL()
	}
	return tmpl.Execute(w, view{CatURL: catURL})
}
