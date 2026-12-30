package novelhomegrid

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// ModuleLabel is the mac_module_label(2) result.
type ModuleLabel struct {
	Name string
	Lang string
}

// cardView is one rendered book card.
type cardView struct {
	Href       string
	Name       string
	PicURL     string
	HasPic     bool
	CoverEmpty template.HTML
	Remarks    template.HTML
	Author     string
	Class      string
	ModuleName string
	ModuleLang string
}

// view is the template data model.
type view struct {
	SectionID    string
	Title        string
	TitleLang    string
	TitleArt     bool
	WordmarkSrc  string
	Subtitle     string
	SubtitleLang string
	Cards        []cardView
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// ThemeAsset mirrors mac_theme_asset(path) (the wordmark img).
	ThemeAsset func(path string) string
	// DetailURL mirrors mac_url_art_detail(a).
	DetailURL func(item Item) string
	// ImgURL mirrors mac_url_img(pic).
	ImgURL func(pic string) string
	// BookCoverEmpty renders the shared book_cover_empty partial.
	BookCoverEmpty func(w io.Writer) error
	// ChapterRemarks renders the shared chapter_remarks partial.
	ChapterRemarks func(w io.Writer, remarks string) error
	// ModuleLabel resolves mac_module_label(2).
	ModuleLabel func() ModuleLabel
	// LangKnown mirrors mac_i18n_key(text, key).
	LangKnown func(text, key string) bool
}

// Config is the full render input for novel_home_grid.
type Config struct {
	Props     Props      `json:"props"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the novel_home_grid template into w for cfg. It mirrors the
// v11 template: the section header (title/wordmark/subtitle) and the nv-book
// card grid are emitted only when there are items. Every dynamic value is
// escaped contextually by html/template; the cover-empty and chapter-remarks
// partials are injected as safe HTML. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	if len(cfg.Items) == 0 {
		return nil
	}

	titleLang := resolveTitleLang(p)
	subtitleLang := resolveSubtitleLang(p)
	// subtitle data-lang is guarded by mac_i18n_key.
	if subtitleLang != "" {
		known := cfg.Resolvers != nil && cfg.Resolvers.LangKnown != nil && cfg.Resolvers.LangKnown(p.Subtitle, subtitleLang)
		if !known {
			subtitleLang = ""
		}
	}

	wordmark := ""
	if p.TitleArt && cfg.Resolvers != nil && cfg.Resolvers.ThemeAsset != nil {
		wordmark = cfg.Resolvers.ThemeAsset("img/banners/feed-title.webp")
	}

	module := ModuleLabel{Name: "小说"}
	if cfg.Resolvers != nil && cfg.Resolvers.ModuleLabel != nil {
		module = cfg.Resolvers.ModuleLabel()
	}
	if module.Name == "" {
		module.Name = "小说"
	}

	cards := make([]cardView, 0, len(cfg.Items))
	for _, it := range cfg.Items {
		cards = append(cards, buildCard(cfg, it, module))
	}

	return tmpl.Execute(w, view{
		SectionID:    p.SectionID,
		Title:        p.Title,
		TitleLang:    titleLang,
		TitleArt:     p.TitleArt,
		WordmarkSrc:  wordmark,
		Subtitle:     p.Subtitle,
		SubtitleLang: subtitleLang,
		Cards:        cards,
	})
}

func buildCard(cfg Config, it Item, module ModuleLabel) cardView {
	cv := cardView{
		Name:       it.ArtName,
		Author:     it.ArtAuthor,
		Class:      firstClass(it.ArtClass),
		ModuleName: module.Name,
		ModuleLang: module.Lang,
	}
	if cfg.Resolvers != nil && cfg.Resolvers.DetailURL != nil {
		cv.Href = cfg.Resolvers.DetailURL(it)
	}
	if it.ArtPic != "" {
		pic := it.ArtPic
		if cfg.Resolvers != nil && cfg.Resolvers.ImgURL != nil {
			pic = cfg.Resolvers.ImgURL(pic)
		}
		cv.HasPic = true
		cv.PicURL = pic
	} else {
		cv.CoverEmpty = renderCoverEmpty(cfg.Resolvers)
	}
	if it.ArtRemarks != "" {
		cv.Remarks = renderRemarks(cfg.Resolvers, it.ArtRemarks)
	}
	return cv
}

func renderCoverEmpty(r *Resolvers) template.HTML {
	if r == nil || r.BookCoverEmpty == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.BookCoverEmpty(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderRemarks(r *Resolvers, remarks string) template.HTML {
	if r == nil || r.ChapterRemarks == nil {
		return template.HTML(template.HTMLEscapeString(remarks))
	}
	var buf bytes.Buffer
	if err := r.ChapterRemarks(&buf, remarks); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
