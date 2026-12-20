package mediaintropanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the media_intro_panel template. Every dynamic value the component
// owns is escaped contextually by html/template: the title in text context,
// the title_lang in attribute context, and the section id in attribute
// context. The intro content is the v11 `{{ content|raw }}` CMS-admin field
// and is emitted verbatim (template.HTML), the same trust boundary as v11.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Subject is the runtime content object the v11 template reads: obj.vod_content,
// obj.art_content and obj.manga_content. The intro uses the first non-empty of
// the three, in that precedence order.
type Subject struct {
	// VodContent is obj.vod_content (highest precedence).
	VodContent string `json:"vod_content,omitempty"`
	// ArtContent is obj.art_content (used when vod_content is empty).
	ArtContent string `json:"art_content,omitempty"`
	// MangaContent is obj.manga_content (used when vod and art are empty).
	MangaContent string `json:"manga_content,omitempty"`
}

// Content resolves the intro content following the v11 precedence chain
// (`obj.vod_content ?: obj.art_content ?: obj.manga_content`). It returns ""
// when all three are empty.
func (s Subject) Content() string {
	if s.VodContent != "" {
		return s.VodContent
	}
	if s.ArtContent != "" {
		return s.ArtContent
	}
	return s.MangaContent
}

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil LangKnown) means "i18n data unavailable", in which case
// no data-lang is emitted — exactly as the v11 template does when
// mac_i18n_key reports the key unknown.
type Resolvers struct {
	// LangKnown reports whether the i18n key (title, title_lang) exists (v11
	// mac_i18n_key). nil = never; data-lang is only emitted for known keys.
	LangKnown func(title, lang string) bool
}

// view is the template data model.
type view struct {
	SectionID string
	Title     string
	DataLang  string
	Content   template.HTML
}

// Render executes the media_intro_panel template into w for the given props
// and subject. It mirrors the v11 template: props are defaulted via
// NormalizeProps, the intro content follows the vod→art→manga precedence, an
// empty content writes nothing (`{% if content %}`), the section id is
// p.id|default('media-intro'), the title carries data-lang only for a known
// i18n key, and the body is the raw CMS content. It performs no I/O beyond
// writing to w.
func Render(w io.Writer, p Props, s Subject, r *Resolvers) error {
	content := s.Content()
	if content == "" {
		return nil
	}
	p = NormalizeProps(p)
	v := view{
		SectionID: p.ID,
		Title:     p.Title,
		Content:   template.HTML(content),
	}
	if p.TitleLang != "" && langKnown(r, p.Title, p.TitleLang) {
		v.DataLang = p.TitleLang
	}
	return tmpl.Execute(w, v)
}

func langKnown(r *Resolvers, title, lang string) bool {
	return r != nil && r.LangKnown != nil && r.LangKnown(title, lang)
}
