package ranklist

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

// itemView is one rendered rank entry.
type itemView struct {
	Rank       int
	Href       string
	IsTop      bool
	HasRemarks bool
	IsTextOnly bool
	Portrait   bool
	CoverAuto  bool
	PosterW    int
	PosterH    int
	Aspect     template.CSS // aspect-ratio style value (manga with cover)
	PicSrc     string
	Fallback   string
	Name       string
	MetaText   string
	Remarks    template.HTML
}

// fillItemView is one rendered fill-grid entry.
type fillItemView struct {
	Href     string
	Name     string
	PicSrc   string
	Fallback string
}

// view is the template data model.
type view struct {
	DataMID   int
	ShowTitle bool
	Title     string
	TitleLang string
	HasRows   bool
	Items     []itemView
	ShowFill  bool
	FillItems []fillItemView
}

// Render executes the rank_list template into w for cfg. It mirrors the v11
// template: the title (period default / type-name override), the ranked ol
// (poster for vod/manga, text-only for art), the empty state, and the optional
// fill grid. Every dynamic value is escaped contextually by html/template; the
// chapter/episode-remarks partials are injected as safe HTML. It performs no
// I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	typeID := intOf(p.Type)

	title, titleLang := resolveTitle(p, typeID)

	fallback := cfg.Context.PathTpl + "page-builder-components/rank_card/empty-state.svg"

	items := make([]itemView, 0, len(cfg.Items))
	for i, it := range cfg.Items {
		items = append(items, buildItem(cfg, it, i+1, fallback))
	}

	showFill := p.Fill && p.Mid != MidArt && p.FillNum > 0 && len(cfg.Items) > 0 && len(cfg.FillItems) > 0
	fillItems := make([]fillItemView, 0, len(cfg.FillItems))
	if showFill {
		for _, it := range cfg.FillItems {
			fillItems = append(fillItems, fillItemView{
				Href:     it.Href,
				Name:     it.Name,
				PicSrc:   resolveImg(cfg.Resolvers, it.Pic),
				Fallback: fallback,
			})
		}
	}

	return tmpl.Execute(w, view{
		DataMID:   p.Mid,
		ShowTitle: !p.HideTitle && title != "",
		Title:     title,
		TitleLang: titleLang,
		HasRows:   len(items) > 0,
		Items:     items,
		ShowFill:  showFill,
		FillItems: fillItems,
	})
}

func buildItem(cfg Config, it Item, rank int, fallback string) itemView {
	iv := itemView{
		Rank:       rank,
		Href:       it.Href,
		IsTop:      rank <= 3,
		HasRemarks: it.Remarks != "",
		IsTextOnly: cfg.Props.Mid == MidArt,
		CoverAuto:  cfg.Props.Mid == MidVod || cfg.Props.Mid == MidManga,
		Name:       it.Name,
		MetaText:   joinMeta(it.Meta),
		PicSrc:     resolveImg(cfg.Resolvers, it.Pic),
		Fallback:   fallback,
	}

	if cfg.Props.Mid == MidManga {
		iv.PosterW, iv.PosterH = 56, 75
		if cfg.Resolvers != nil && cfg.Resolvers.TypeCover != nil {
			if tc := cfg.Resolvers.TypeCover(it.TypeID); tc != nil {
				if tc.Orient == "v" {
					iv.Portrait = true
				}
				if tc.W > 0 && tc.H > 0 {
					iv.Aspect = template.CSS(strconv.Itoa(tc.W) + " / " + strconv.Itoa(tc.H))
				}
			}
		}
		iv.Remarks = renderChapterRemarks(cfg.Resolvers, it.Remarks)
	} else if cfg.Props.Mid == MidVod {
		iv.PosterW, iv.PosterH = 120, 70
		iv.Remarks = renderEpisodeRemarks(cfg.Resolvers, it.Remarks)
	}

	return iv
}

func resolveImg(r *Resolvers, pic string) string {
	if pic == "" {
		return ""
	}
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(pic)
	}
	return pic
}

func joinMeta(meta []string) string {
	out := ""
	for _, m := range meta {
		if m == "" {
			continue
		}
		if out != "" {
			out += " · "
		}
		out += m
	}
	return out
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

func renderEpisodeRemarks(r *Resolvers, remarks string) template.HTML {
	if r == nil || r.EpisodeRemarks == nil {
		return template.HTML(template.HTMLEscapeString(remarks))
	}
	var buf bytes.Buffer
	if err := r.EpisodeRemarks(&buf, remarks); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// intOf mirrors the PHP (int) cast on the type prop.
func intOf(raw any) int {
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	default:
		return 0
	}
}
