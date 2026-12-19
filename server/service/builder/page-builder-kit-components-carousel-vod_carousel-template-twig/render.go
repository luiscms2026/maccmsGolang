package vodcarousel

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// slideView is one rendered slide with its resolved display fields and loop
// position, so the template stays a pure presentation layer.
type slideView struct {
	Kind  string // SlideKindItem | SlideKindAd
	Index int    // 0-based (v11 loop.index0)
	N     int    // 1-based (v11 loop.index)
	First bool

	// item branch
	Name   string
	URL    string
	Pic    string
	Orient string // "v" or "" (never "h" in this component)

	// ad branch
	Title   string // _ad.note|default('轮播广告')
	Note    string // _ad.note; empty -> localized fallback
	HasNote bool
	PicHTML template.HTML // ad_pic_html(...) resolved upstream
}

// view is the template data model.
type view struct {
	DataCoverKind string // "book" when bind == art (v11 data-cover-kind)
	Slides        []slideView
}

// Render executes the vod_carousel template into w for the given props and
// already-resolved slides (items and/or ads, as produced by ad_interleave).
// It mirrors the v11 template: props are defaulted via Normalize, a slide list
// with no item slide renders nothing (v11 `{% if items is not empty %}`), and
// the cover resolver supplies the vertical-cover orientation for vod slides
// (manga/art slides are always vertical when they have no distinct wide image).
// Every dynamic field is escaped contextually by html/template; the ad picture
// HTML is the single caller-supplied safe fragment (the v11 `|raw`). Render
// never performs I/O beyond writing to w.
func Render(w io.Writer, p Props, slides []Slide, cover CoverResolver) error {
	p = p.Normalize()
	if !hasItemSlide(slides) {
		return nil
	}
	v := buildView(p, slides, cover)
	return tmpl.Execute(w, v)
}

// hasItemSlide reports whether the slide list contains at least one item slide,
// mirroring the template's `items is not empty` guard (ad-only lists render
// nothing, because ad_interleave yields an empty list when there are no items).
func hasItemSlide(slides []Slide) bool {
	for _, s := range slides {
		if s.Kind == SlideKindItem {
			return true
		}
	}
	return false
}

func buildView(p Props, slides []Slide, cover CoverResolver) view {
	v := view{}
	if p.Bind == BindArt {
		v.DataCoverKind = "book"
	}
	v.Slides = make([]slideView, 0, len(slides))
	for i, s := range slides {
		sv := slideView{Kind: s.Kind, Index: i, N: i + 1, First: i == 0}
		switch s.Kind {
		case SlideKindAd:
			if s.Ad != nil {
				sv.URL = s.Ad.URL
				sv.Note = s.Ad.Note
				sv.HasNote = strings.TrimSpace(s.Ad.Note) != ""
				sv.Title = sv.Note
				if !sv.HasNote {
					sv.Title = "轮播广告"
				}
				sv.PicHTML = s.Ad.PicHTML
			}
		default:
			if s.Item != nil {
				it := *s.Item
				sv.Name = it.Name
				sv.URL = it.URL
				sv.Pic = displayPic(it)
				sv.Orient = orientOf(p.Bind, it, cover)
			}
		}
		v.Slides = append(v.Slides, sv)
	}
	return v
}

// displayPic returns the display image: pic_wide when present, else pic (v11
// mac_url_img(vo.pic_wide|default(vo.pic))).
func displayPic(it Item) string {
	if it.PicWide != "" {
		return it.PicWide
	}
	return it.Pic
}

// orientOf reproduces the v11 template's orientation rule: only when the row
// has no distinct wide image (pic_wide == pic) does the component compute an
// orientation — manga/art are always vertical, vod is vertical only when its
// category cover orient is vertical.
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
