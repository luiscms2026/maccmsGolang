package contentfeed

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the refresh-wrapper template data model. The feed body is injected
// verbatim as template.HTML (the delegated list component escapes its own
// output), and every attribute value is escaped contextually by html/template.
type view struct {
	Bind   string // data-bind (html-attr escaped)
	Num    int    // data-num
	TypeID int    // data-type
	By     string // data-by (html-attr escaped)
	Cover  bool   // data-type-cover present
	CoverW int
	CoverH int
	CoverO string // orient
	Body   template.HTML
}

// Render executes the content_feed template into w for cfg. It mirrors the v11
// template: props are defaulted via Normalize, the type id resolves through the
// pb_list_type_id macro, the refresh flag is computed, the feed body is rendered
// through the delegated list component, and — only when refresh is on — the
// body is wrapped in the "换一换" container. It performs no I/O beyond writing
// to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	body := renderBody(cfg.Resolvers, ChildForBind(p.Bind), p)

	typeID := resolveTypeID(p.Type, cfg.Context.CurTypeID)
	if !useRefresh(p) {
		_, err := io.WriteString(w, string(body))
		return err
	}

	v := view{
		Bind:   p.Bind,
		Num:    p.Num,
		TypeID: typeID,
		By:     p.By,
		Body:   body,
	}
	if c := coverFor(cfg.Resolvers, typeID); c != nil {
		v.Cover = true
		v.CoverW = c.W
		v.CoverH = c.H
		v.CoverO = c.Orient
	}
	return tmpl.Execute(w, v)
}

// renderBody delegates the list body to the bind-specific list component; a nil
// resolver/child renders an empty body.
func renderBody(r *Resolvers, kind ChildKind, p Props) template.HTML {
	if r == nil || r.Child == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Child(&buf, kind, p); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// coverFor resolves mac_type_cover(type_id); a nil resolver (or typeID <= 0)
// returns nil (no data-type-cover).
func coverFor(r *Resolvers, typeID int) *Cover {
	if r == nil || r.TypeCover == nil || typeID <= 0 {
		return nil
	}
	return r.TypeCover(typeID)
}

// FormatCover mirrors the v11 `data-type-cover="{{w}}/{{h}}:{{orient}}"`.
func (c Cover) Format() string {
	return strconv.Itoa(c.W) + "/" + strconv.Itoa(c.H) + ":" + c.Orient
}
