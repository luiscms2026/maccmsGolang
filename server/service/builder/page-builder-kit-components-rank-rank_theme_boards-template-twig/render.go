package rankthemeboards

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model.
type view struct {
	Boards []template.HTML
}

// Render executes the rank_theme_boards template into w for cfg. It mirrors the
// v11 template: the wrapper div plus one np2_rank_board section per board. It
// performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	var boards []template.HTML
	if cfg.Resolvers != nil && cfg.Resolvers.Boards != nil {
		for _, b := range cfg.Resolvers.Boards() {
			boards = append(boards, renderBoard(cfg.Resolvers, b))
		}
	}
	return tmpl.Execute(w, view{Boards: boards})
}

// renderBoard delegates one np2_rank_board section.
func renderBoard(r *Resolvers, b Board) template.HTML {
	if r == nil || r.Board == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Board(&buf, b); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
