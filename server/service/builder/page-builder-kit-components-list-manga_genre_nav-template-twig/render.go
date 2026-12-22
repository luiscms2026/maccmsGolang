package mangagenrenav

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// pillView is one rendered genre pill.
type pillView struct {
	Href  string
	Label string
}

// view is the template data model.
type view struct {
	Pills  []pillView
	AllURL string
}

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable".
type Resolvers struct {
	// TypeURL mirrors mac_url_type(t) → pill href.
	TypeURL func(t TypeItem) string
	// AllURL is the resolved "全部" href (mac_top_types → mac_url_type /
	// mac_url). nil yields an empty href.
	AllURL func() string
}

// Config is the full render input for manga_genre_nav.
type Config struct {
	Props     Props      `json:"props"`
	Items     []TypeItem `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the manga_genre_nav template into w for cfg. It mirrors the
// v11 template: the genre nav (one pill per genre + the 全部 › more pill) is
// emitted only when there are genres. Every dynamic value is escaped
// contextually by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	_ = cfg.Props.Normalize() // num/more_url are data-fetch concerns, not rendered

	if len(cfg.Items) == 0 {
		return nil
	}

	typeURL := func(t TypeItem) string { return "" }
	if cfg.Resolvers != nil && cfg.Resolvers.TypeURL != nil {
		typeURL = cfg.Resolvers.TypeURL
	}
	allURL := ""
	if cfg.Resolvers != nil && cfg.Resolvers.AllURL != nil {
		allURL = cfg.Resolvers.AllURL()
	}

	pills := make([]pillView, 0, len(cfg.Items))
	for _, t := range cfg.Items {
		pills = append(pills, pillView{Href: typeURL(t), Label: t.TypeName})
	}

	return tmpl.Execute(w, view{Pills: pills, AllURL: allURL})
}
