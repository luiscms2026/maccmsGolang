package carouselcompact

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// slide is one rendered carousel item with its resolved orientation and loop
// position, so the template stays a pure presentation layer.
type slide struct {
	Name   string
	URL    string
	Pic    string
	Orient string // "v" or "" (never "h" in this component)
	Index  int    // 0-based (v11 loop.index0)
	First  bool
}

// view is the template data model.
type view struct {
	DataCoverKind string // "book" when bind == art (v11 data-cover-kind)
	Slides        []slide
	Label         string // items[0].name (v11 footer label)
}

// Render executes the carousel-compact template into w for the given props and
// already-resolved items. It mirrors the v11 template: props are defaulted and
// clamped via Normalize, an empty item list renders nothing, and the cover
// resolver supplies the vertical-cover orientation for vod slides (manga/art
// slides are always vertical). Every item field is escaped contextually by
// html/template. It never performs I/O beyond writing to w.
func Render(w io.Writer, p Props, items []Item, cover CoverResolver) error {
	p = p.Normalize()
	if len(items) == 0 {
		return nil
	}
	v := buildView(p, items, cover)
	return tmpl.Execute(w, v)
}

func buildView(p Props, items []Item, cover CoverResolver) view {
	v := view{Label: items[0].Name}
	if p.Bind == BindArt {
		v.DataCoverKind = "book"
	}
	v.Slides = make([]slide, 0, len(items))
	for i, it := range items {
		v.Slides = append(v.Slides, slide{
			Name:   it.Name,
			URL:    it.URL,
			Pic:    it.Pic,
			Orient: orientOf(p.Bind, it.TypeID, cover),
			Index:  i,
			First:  i == 0,
		})
	}
	return v
}

// orientOf reproduces the v11 template's orientation rule:
//   - manga/art are always vertical;
//   - vod is vertical only when its category cover orient is vertical.
func orientOf(bind string, typeID int, cover CoverResolver) string {
	if bind == BindManga || bind == BindArt {
		return OrientVertical
	}
	if cover == nil {
		return ""
	}
	if c := cover(typeID); c != nil && c.Orient == OrientVertical {
		return OrientVertical
	}
	return ""
}
