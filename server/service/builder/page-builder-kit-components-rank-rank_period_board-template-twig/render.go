package rankperiodboard

import (
	"bytes"
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// tabView is one rendered period tab.
type tabView struct {
	Key   string
	Label string
	Lang  string
	On    bool
}

// panelView is one rendered period panel.
type panelView struct {
	Key  string
	On   bool
	Body template.HTML
}

// view is the template data model.
type view struct {
	ShowTitle     bool
	Title         string
	DefaultPeriod string
	RankBase      string
	Tabs          []tabView
	Panels        []panelView
}

// Render executes the rank_period_board template into w for cfg. It mirrors the
// v11 template: the title, the day/week/month tabs, and the three rank_list
// panels (delegated via the RankList resolver). It performs no I/O beyond
// writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	defaultPeriod := clampPeriod(p.Period)
	typeID := intOf(p.Type)

	rankBase := ""
	if cfg.Resolvers != nil && cfg.Resolvers.URL != nil {
		rankBase = cfg.Resolvers.URL("label/rank")
	}

	tabs := make([]tabView, 0, 3)
	panels := make([]panelView, 0, 3)
	for _, key := range PeriodValues {
		tabs = append(tabs, tabView{
			Key:   key,
			Label: periodLabel[key],
			Lang:  periodLang[key],
			On:    defaultPeriod == key,
		})

		body := renderRankList(cfg.Resolvers, p, typeID, key)
		panels = append(panels, panelView{Key: key, On: defaultPeriod == key, Body: body})
	}

	return tmpl.Execute(w, view{
		ShowTitle:     !p.HideTitle && p.Title != "",
		Title:         p.Title,
		DefaultPeriod: defaultPeriod,
		RankBase:      rankBase,
		Tabs:          tabs,
		Panels:        panels,
	})
}

// renderRankList delegates one period panel to the rank_list component.
func renderRankList(r *Resolvers, p Props, typeID int, period string) template.HTML {
	if r == nil || r.RankList == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.RankList(&buf, p.Num, typeID, p.Mid, period); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
