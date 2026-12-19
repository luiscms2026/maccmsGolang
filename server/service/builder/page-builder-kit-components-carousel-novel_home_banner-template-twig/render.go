package novelhomebanner

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// maxBlurbRunes mirrors the v11 template's `a.blurb|slice(0, 42)` truncation.
const maxBlurbRunes = 42

// slide is one rendered banner entry with its resolved display fields, so the
// template stays a pure presentation layer.
type slide struct {
	Name  string
	URL   string
	Pic   string
	Blurb string // pre-truncated to maxBlurbRunes runes
	// BlurbTruncated is true when the original blurb exceeded maxBlurbRunes
	// runes (v11 `a.blurb|length > 42`), in which case the template appends "…".
	BlurbTruncated bool
	// HasBlurb mirrors v11 `{% if a.blurb %}`; false renders the localized
	// "精选推荐" fallback.
	HasBlurb bool
}

// view is the template data model. Cta/CtaLang are bind-derived and shared by
// every slide (v11 `{% set cta %}...{% set cta_lang %}...`).
type view struct {
	Cta     string
	CtaLang string
	HasNav  bool // len(items) > 1 (v11 `{% if banner_list|length > 1 %}`)
	Slides  []slide
}

// Render executes the novel_home_banner template into w for the given props and
// already-resolved items. It mirrors the v11 template: props are defaulted via
// Normalize, an empty item list renders nothing (v11 `{% if banner_list is not
// empty %}`), the prev/next buttons render only with more than one item, and
// the CTA label/i18n key are derived from bind. Every dynamic field is escaped
// contextually by html/template. Render never performs I/O beyond writing to w.
func Render(w io.Writer, p Props, items []Item) error {
	p = p.Normalize()
	if len(items) == 0 {
		return nil
	}
	v := buildView(p, items)
	return tmpl.Execute(w, v)
}

func buildView(p Props, items []Item) view {
	v := view{
		Cta:     ctaText(p.Bind),
		CtaLang: ctaLangKey(p.Bind),
		HasNav:  len(items) > 1,
	}
	v.Slides = make([]slide, 0, len(items))
	for _, it := range items {
		v.Slides = append(v.Slides, slide{
			Name:           it.Name,
			URL:            it.URL,
			Pic:            it.Pic,
			Blurb:          truncateRunes(it.Blurb, maxBlurbRunes),
			BlurbTruncated: len([]rune(it.Blurb)) > maxBlurbRunes,
			HasBlurb:       it.Blurb != "",
		})
	}
	return v
}

// ctaText mirrors v11 `cta = bind == 'art' ? '立即阅读' : (bind == 'manga' ?
// '开始阅读' : '立即观看')`.
func ctaText(bind string) string {
	switch bind {
	case BindArt:
		return CtaArt
	case BindManga:
		return CtaManga
	default:
		return CtaVod
	}
}

// ctaLangKey mirrors v11 `cta_lang = bind == 'art' ? 'manga_spot_read' :
// (bind == 'manga' ? 'manga_read_now' : 'novel_banner_cta_watch')`.
func ctaLangKey(bind string) string {
	switch bind {
	case BindArt:
		return CtaLangArt
	case BindManga:
		return CtaLangManga
	default:
		return CtaLangVod
	}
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
