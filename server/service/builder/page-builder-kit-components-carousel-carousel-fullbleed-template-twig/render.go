package carouselfullbleed

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// maxBlurbRunes mirrors the v11 template's `vo.blurb|slice(0, 80)` truncation.
const maxBlurbRunes = 80

// slide is one rendered carousel item with its resolved image, orientation and
// loop position, so the template stays a pure presentation layer.
type slide struct {
	Name   string
	URL    string
	Pic    string // pic_wide falling back to pic
	Orient string // "v" or "" (never "h" in this component)
	Index  int    // 0-based (v11 loop.index0)
	N      int    // 1-based (v11 loop.index, for the dot aria-label)
	First  bool
	Blurb  string // pre-truncated to maxBlurbRunes runes, "" when absent
}

// view is the template data model.
type view struct {
	DataCoverKind string // "book" when bind == art (v11 data-cover-kind)
	Slides        []slide
}

// Render executes the carousel-fullbleed template into w for the given props
// and already-resolved items. It mirrors the v11 template: props are defaulted
// and clamped via Normalize, an empty item list renders nothing, the slide
// image is pic_wide falling back to pic, and the cover resolver supplies the
// vertical-cover orientation for vod slides only when there is no distinct
// wide image (manga/art slides are always vertical in that case). Every item
// field is escaped contextually by html/template. It never performs I/O beyond
// writing to w.
func Render(w io.Writer, p Props, items []Item, cover CoverResolver) error {
	p = p.Normalize()
	if len(items) == 0 {
		return nil
	}
	v := buildView(p, items, cover)
	return tmpl.Execute(w, v)
}

func buildView(p Props, items []Item, cover CoverResolver) view {
	v := view{}
	if p.Bind == BindArt {
		v.DataCoverKind = "book"
	}
	v.Slides = make([]slide, 0, len(items))
	for i, it := range items {
		v.Slides = append(v.Slides, slide{
			Name:   it.Name,
			URL:    it.URL,
			Pic:    slidePic(it),
			Orient: orientOf(p.Bind, it, cover),
			Index:  i,
			N:      i + 1,
			First:  i == 0,
			Blurb:  truncateRunes(it.Blurb, maxBlurbRunes),
		})
	}
	return v
}

// slidePic mirrors v11 `mac_url_img(vo.pic_wide|default(vo.pic))`: use the wide
// image when present, otherwise the cover image.
func slidePic(it Item) string {
	if it.PicWide != "" {
		return it.PicWide
	}
	return it.Pic
}

// orientOf reproduces the v11 template's orientation rule:
//   - the orientation is only computed when there is no distinct wide image
//     (v11 defaults an absent pic_wide/pic to the empty string and compares
//     them, i.e. PicWide == Pic);
//   - a distinct wide image (PicWide != Pic) is already a wide bleed, so no
//     vertical orientation is emitted;
//   - otherwise manga/art are always vertical, and vod is vertical only when
//     its category cover orient is vertical.
func orientOf(bind string, it Item, cover CoverResolver) string {
	if it.PicWide != it.Pic {
		return ""
	}
	if bind == BindManga || bind == BindArt {
		return OrientVertical
	}
	if cover == nil {
		return ""
	}
	if c := cover(it.TypeID); c != nil && c.Orient == OrientVertical {
		return OrientVertical
	}
	return ""
}

// truncateRunes returns the first n runes of s (or the whole string when it is
// shorter), matching the multibyte-safe Twig slice semantics of the v11
// template. It never splits a UTF-8 code point.
func truncateRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}
