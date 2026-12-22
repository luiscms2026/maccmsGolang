package breadcrumb

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// itemView is one rendered breadcrumb item with its "is last" flag.
type itemView struct {
	Item Item
	Last bool
}

// view is the template data model.
type view struct {
	Sep   string
	Items []itemView
}

// Config is the full render input for breadcrumb.
type Config struct {
	Props   Props   `json:"props"`
	Context Context `json:"context"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps(), Context: Context{HomePath: "/"}}
}

// Render executes the breadcrumb template into w for cfg. It mirrors the v11
// template: sep defaults to "›", auto (with an empty items list) derives the
// items from the context, and each item renders as an <a> (url) or <span> with
// the sep between items. Every dynamic value is escaped contextually by
// html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	items := p.Items
	if p.Auto && len(items) == 0 {
		items = autoItems(cfg.Context)
	}
	if len(items) == 0 {
		return nil
	}
	vs := make([]itemView, len(items))
	for i, it := range items {
		vs[i] = itemView{Item: it, Last: i == len(items)-1}
	}
	return tmpl.Execute(w, view{Sep: p.Sep, Items: vs})
}
