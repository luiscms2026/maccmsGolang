package mangahomerow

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

// cardView is one rendered manga poster card.
type cardView struct {
	Href         string
	PicURL       string
	ShowTip      bool
	SerialTip    template.HTML
	Name         string
	MetaClass    string
	MetaMode     string // "" (class-only) | "hot" | "recent"
	MetaHotCount int
	MetaRemarks  template.HTML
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

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable".
type Resolvers struct {
	// DetailURL mirrors mac_url_manga_detail(vo).
	DetailURL func(item MangaItem) string
	// ImgURL mirrors mac_url_img(pic).
	ImgURL func(pic string) string
	// SerialTip renders the shared manga_serial_tip partial.
	SerialTip func(w io.Writer, item MangaItem) error
	// ChapterRemarks renders the shared chapter_remarks partial.
	ChapterRemarks func(w io.Writer, remarks string) error
	// MoreHref is the resolved "更多" href (mac_top_types → mac_url_type /
	// mac_url). nil yields an empty href.
	MoreHref func() string
	// LangKnown mirrors mac_i18n_key(text, key).
	LangKnown func(text, key string) bool
}

// Config is the full render input for manga_home_row.
type Config struct {
	Props     Props       `json:"props"`
	Items     []MangaItem `json:"-"`
	Resolvers *Resolvers  `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the manga_home_row template into w for cfg. It mirrors the
// v11 template: the by-config header (title/subtitle/更多) and the card track
// are emitted only when there are items. Every dynamic value is escaped
// contextually by html/template; the serial-tip and chapter-remarks shared
// partials are injected as safe HTML. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	by := resolveBy(p)
	cfg2 := byConfigs[by]

	if len(cfg.Items) == 0 {
		return nil
	}

	title := resolveTitle(p, cfg2)
	titleLang := resolveTitleLang(p, cfg2)
	subtitle := resolveSubtitle(p, cfg2)
	subtitleLang := resolveSubtitleLang(p, cfg2)

	// data-lang only when the i18n dictionary reports the text is still the
	// key's default Chinese.
	langKnown := func(text, key string) bool {
		if cfg.Resolvers != nil && cfg.Resolvers.LangKnown != nil {
			return cfg.Resolvers.LangKnown(text, key)
		}
		return false
	}
	if titleLang != "" && !langKnown(title, titleLang) {
		titleLang = ""
	}
	if subtitleLang != "" && !langKnown(subtitle, subtitleLang) {
		subtitleLang = ""
	}

	moreHref := ""
	if cfg.Resolvers != nil && cfg.Resolvers.MoreHref != nil {
		moreHref = cfg.Resolvers.MoreHref()
	}

	cards := make([]cardView, 0, len(cfg.Items))
	for _, it := range cfg.Items {
		cards = append(cards, buildCard(cfg, it, cfg2))
	}

	return tmpl.Execute(w, view{
		RowMod:       rowMod(by),
		SectionID:    resolveSectionID(p, by),
		Title:        title,
		TitleLang:    titleLang,
		Subtitle:     subtitle,
		SubtitleLang: subtitleLang,
		MoreHref:     moreHref,
		Cards:        cards,
	})
}

func buildCard(cfg Config, it MangaItem, c byConfig) cardView {
	cv := cardView{
		Name:      it.MangaName,
		MetaClass: classTokens(it.MangaClass),
		MetaMode:  c.Meta,
		ShowTip:   c.ShowTip,
	}
	if cfg.Resolvers != nil && cfg.Resolvers.DetailURL != nil {
		cv.Href = cfg.Resolvers.DetailURL(it)
	}
	pic := it.MangaPic
	if cfg.Resolvers != nil && cfg.Resolvers.ImgURL != nil {
		pic = cfg.Resolvers.ImgURL(pic)
	}
	cv.PicURL = pic

	if c.ShowTip {
		cv.SerialTip = renderSerialTip(cfg.Resolvers, it)
	}
	switch c.Meta {
	case "hot":
		n := it.MangaHitsWeek
		if n == 0 {
			n = it.MangaHits
		}
		cv.MetaHotCount = n
	case "recent":
		if strings.TrimSpace(it.MangaRemarks) != "" {
			cv.MetaRemarks = renderChapterRemarks(cfg.Resolvers, it.MangaRemarks)
		}
	}
	return cv
}

// classTokens mirrors `manga_class|split(',')|slice(0,2)|join(' ')` (each token
// trimmed).
func classTokens(class string) string {
	parts := strings.Split(class, ",")
	if len(parts) > 2 {
		parts = parts[:2]
	}
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return strings.Join(parts, " ")
}

func renderSerialTip(r *Resolvers, it MangaItem) template.HTML {
	if r == nil || r.SerialTip == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.SerialTip(&buf, it); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderChapterRemarks(r *Resolvers, remarks string) template.HTML {
	if r == nil || r.ChapterRemarks == nil {
		return template.HTML(template.HTMLEscapeString(remarks))
	}
	var buf bytes.Buffer
	if err := r.ChapterRemarks(&buf, remarks); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
