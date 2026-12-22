package novelhomerow

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// cardView is one rendered book card.
type cardView struct {
	Href    string
	Name    string
	PicURL  string
	HasPic  bool
	Remarks template.HTML
	Author  string
	Class   string
}

// view is the template data model.
type view struct {
	RowMod       string
	SectionID    string
	Title        string
	TitleLang    string
	Subtitle     string
	SubtitleLang string
	MoreHref     string
	Cards        []cardView
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// DetailURL mirrors mac_url_art_detail(a).
	DetailURL func(item Item) string
	// ImgURL mirrors mac_url_img(pic).
	ImgURL func(pic string) string
	// ChapterRemarks renders the shared chapter_remarks partial.
	ChapterRemarks func(w io.Writer, remarks string) error
	// MoreBase is the resolved 更多 base href (mac_top_types → mac_url_type /
	// mac_url).
	MoreBase func() string
	// LangKnown mirrors mac_i18n_key(text, key).
	LangKnown func(text, key string) bool
}

// Config is the full render input for novel_home_row.
type Config struct {
	Props     Props      `json:"props"`
	Items     []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the novel_home_row template into w for cfg. It mirrors the
// v11 template: the preset header (title/subtitle/更多) and the card track are
// emitted only when there are items. Every dynamic value is escaped contextually
// by html/template; the chapter-remarks partial is injected as safe HTML.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	cfg2 := presetConfigs[p.Preset]

	if len(cfg.Items) == 0 {
		return nil
	}

	title := resolveTitle(p, cfg2)
	titleLang := resolveTitleLang(p, cfg2)
	subtitle := resolveSubtitle(p, cfg2)
	subtitleLang := resolveSubtitleLang(p, cfg2)

	langKnown := func(text, key string) bool {
		return cfg.Resolvers != nil && cfg.Resolvers.LangKnown != nil && cfg.Resolvers.LangKnown(text, key)
	}
	if titleLang != "" && !langKnown(title, titleLang) {
		titleLang = ""
	}
	if subtitleLang != "" && !langKnown(subtitle, subtitleLang) {
		subtitleLang = ""
	}

	moreHref := ""
	if cfg.Resolvers != nil && cfg.Resolvers.MoreBase != nil {
		base := cfg.Resolvers.MoreBase()
		sep := "?"
		if strings.Contains(base, "?") {
			sep = "&"
		}
		moreHref = base + sep + "by=" + cfg2.MoreBy
	}

	cards := make([]cardView, 0, len(cfg.Items))
	for _, it := range cfg.Items {
		cards = append(cards, buildCard(cfg, it))
	}

	return tmpl.Execute(w, view{
		RowMod:       p.Preset,
		SectionID:    resolveSectionID(p, cfg2),
		Title:        title,
		TitleLang:    titleLang,
		Subtitle:     subtitle,
		SubtitleLang: subtitleLang,
		MoreHref:     moreHref,
		Cards:        cards,
	})
}

func buildCard(cfg Config, it Item) cardView {
	cv := cardView{
		Name:   it.ArtName,
		Author: it.ArtAuthor,
		Class:  firstClass(it.ArtClass),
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
	}
	if it.ArtRemarks != "" {
		cv.Remarks = renderRemarks(cfg.Resolvers, it.ArtRemarks)
	}
	return cv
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
