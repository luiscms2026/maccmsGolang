package commentfeed

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// itemView is one rendered comment row.
type itemView struct {
	Avatar    string
	Name      string
	Anonymous bool
	TimeLabel string
	Body      template.HTML
	Replies   []replyView
}

// replyView is one nested reply.
type replyView struct {
	Name      string
	TimeLabel string
	Body      template.HTML
}

// view is the template data model.
type view struct {
	HasItems bool
	Items    []itemView
	Paging   template.HTML
	Empty    template.HTML
}

// Render executes the comment_feed template into w for cfg. It mirrors the v11
// template: num resolves via comment.pagesize fallback, paging is defaulted,
// each comment renders avatar/name/time/body + nested replies, and an empty
// list renders the empty-state while paging renders the paging partial. Every
// component-owned field is escaped contextually; the em-replaced body is safe
// HTML injected verbatim. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	v := buildView(cfg, p)
	return tmpl.Execute(w, v)
}

func buildView(cfg Config, p Props) view {
	items := cfg.Items
	v := view{HasItems: len(items) > 0}
	if v.HasItems {
		v.Items = make([]itemView, 0, len(items))
		for _, c := range items {
			v.Items = append(v.Items, buildItem(cfg, c))
		}
		if p.Paging {
			v.Paging = renderPaging(cfg.Resolvers)
		}
	} else {
		v.Empty = renderEmpty(cfg.Resolvers)
	}
	return v
}

func buildItem(cfg Config, c Comment) itemView {
	v := itemView{
		Name:    c.Name,
		Body:    emReplace(cfg.Resolvers, c.Content),
		Avatar:  portrait(cfg.Resolvers, c.UserID, c.Name),
		Replies: make([]replyView, 0, len(c.Sub)),
	}
	if v.Name == "" {
		v.Anonymous = true
	}
	v.TimeLabel = dateFmt(cfg.Resolvers, c.Time)
	for _, r := range c.Sub {
		v.Replies = append(v.Replies, replyView{
			Name:      r.Name,
			TimeLabel: dateFmt(cfg.Resolvers, r.Time),
			Body:      emReplace(cfg.Resolvers, r.Content),
		})
	}
	return v
}

func portrait(r *Resolvers, userID int, name string) string {
	if r != nil && r.Portrait != nil {
		return r.Portrait(userID, name)
	}
	return ""
}

func dateFmt(r *Resolvers, unix int64) string {
	if unix == 0 {
		return ""
	}
	if r != nil && r.DateFmt != nil {
		return r.DateFmt(unix)
	}
	return DateFmtDefault(unix)
}

func emReplace(r *Resolvers, content string) template.HTML {
	if content == "" {
		return ""
	}
	if r != nil && r.EmReplace != nil {
		return r.EmReplace(content)
	}
	// Degraded: escape the raw content as text (no em replacement).
	return template.HTML(template.HTMLEscapeString(content))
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
