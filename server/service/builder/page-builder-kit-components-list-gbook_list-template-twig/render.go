package gbooklist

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

// itemView is one rendered message item.
type itemView struct {
	GbookID       int
	Hue           string
	HasPortrait   bool
	PortraitSrc   string
	AvatarLetter  string
	Name          string
	Guest         bool
	Time          template.HTML
	TimeAttr      string
	Content       string
	Reply         string
	ReplyTime     template.HTML
	ReplyTimeAttr string
}

// view is the template data model.
type view struct {
	HideTitle bool
	Title     string
	TitleLang string
	Count     int
	Items     []itemView
	Empty     bool
	Paging    template.HTML
}

// Render executes the gbook_list template into w for cfg. It mirrors the v11
// template: num (props → pagesize → 20), title (trimmed, default 全部留言),
// count (total → list length), one item per message (avatar / name / relative
// time / content / optional reply), the inline empty state, and the paging
// footer (use_paging && items non-empty). Every dynamic value is escaped
// contextually by html/template; mac_day and the paging partial are injected as
// safe HTML. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	_ = resolveNum(p, cfg.Context) // num is a data-fetch concern, not rendered

	title := strings.TrimSpace(p.Title)
	titleLang := ""
	if title == "" {
		title = "全部留言"
		titleLang = "string_gbook_list"
	}

	count := cfg.Total
	if count <= 0 {
		count = len(cfg.Items)
	}

	items := make([]itemView, 0, len(cfg.Items))
	for i, g := range cfg.Items {
		items = append(items, buildItem(cfg, g, avatarHues[i%len(avatarHues)]))
	}

	var pagingHTML template.HTML
	if p.Paging && len(cfg.Items) > 0 {
		pagingHTML = renderPaging(cfg.Resolvers)
	}

	return tmpl.Execute(w, view{
		HideTitle: p.HideTitle,
		Title:     title,
		TitleLang: titleLang,
		Count:     count,
		Items:     items,
		Empty:     len(items) == 0,
		Paging:    pagingHTML,
	})
}

func buildItem(cfg Config, g GbookItem, hue string) itemView {
	iv := itemView{Hue: hue, GbookID: g.GbookID}

	// Avatar: portrait img when user has a real portrait, else the first
	// letter of the name (访客 fallback).
	portrait := ""
	if g.UserID > 0 {
		portrait = g.UserPortrait
	}
	hasPortrait := portrait != "" && !strings.Contains(portrait, "touxiang.png")
	name := strings.TrimSpace(g.GbookName)
	if name == "" {
		iv.Guest = true
		name = "访客"
	}
	iv.AvatarLetter = firstRune(name)
	if hasPortrait {
		src := portrait
		if cfg.Resolvers != nil && cfg.Resolvers.ImgURL != nil {
			src = cfg.Resolvers.ImgURL(src)
		}
		iv.HasPortrait = true
		iv.PortraitSrc = src
	}
	iv.Name = name

	iv.TimeAttr = g.GbookTime
	iv.Time = dayFmt(cfg.Resolvers, g.GbookTime)
	iv.Content = g.GbookContent
	iv.Reply = g.GbookReply
	if strings.TrimSpace(g.GbookReplyTime) != "" && g.GbookReplyTime != "0" {
		iv.ReplyTimeAttr = g.GbookReplyTime
		iv.ReplyTime = dayFmt(cfg.Resolvers, g.GbookReplyTime)
	}
	return iv
}

func dayFmt(r *Resolvers, datetime string) template.HTML {
	if r != nil && r.DayFmt != nil {
		return r.DayFmt(datetime)
	}
	return template.HTML(template.HTMLEscapeString(datetime))
}

func renderPaging(r *Resolvers) template.HTML {
	if r == nil || r.Paging == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Paging(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// firstRune returns the first rune of s, falling back to 访客.
func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return "访"
}
