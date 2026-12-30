package sitemap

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

// chipView is one rendered chip link.
type chipView struct {
	Href  string
	Label string
	Lang  string
	Abs   bool
}

// panelView is one rendered channel panel.
type panelView struct {
	Title     string
	TitleLang string
	Custom    bool
	Chips     []chipView
	EmptyMeta string // "暂无栏目" for the vod panel when empty
}

// mediaView is one rendered recent media item.
type mediaView struct {
	Href   string
	Title  string
	Pic    template.HTML // pb.lazy_img output
	PayTag template.HTML // vod_paytag output
}

// view is the template data model.
type view struct {
	ThemeAds    template.HTML
	Panels      []panelView
	RecentEmpty bool
	Recent      []mediaView
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// ThemeAds renders the shared theme_ads partial (slot icon1).
	ThemeAds func(w io.Writer) error
	// VodTypes / MangaTypes / ArtTypes resolve mac_type lists.
	VodTypes   func() []TypeItem
	MangaTypes func() []TypeItem
	ArtTypes   func() []TypeItem
	// TypeURL mirrors mac_url_type(t).
	TypeURL func(t TypeItem) string
	// NavURL mirrors mac_url(route) for the fixed nav chips.
	NavURL func(route string) string
	// RecentItems resolves the recent media list.
	RecentItems func() []RecentItem
	// RecentURL mirrors mac_url_vod_click(vo).
	RecentURL func(item RecentItem) string
	// LazyImg renders the shared pb.lazy_img(pic, name).
	LazyImg func(w io.Writer, pic, name string) error
	// PayTag renders the shared vod_paytag partial.
	PayTag func(w io.Writer, item RecentItem) error
	// CustomNav resolves mac_theme_design().navbar.links.
	CustomNav func() []NavLink
}

// Config is the full render input for site_map.
type Config struct {
	Props     Props      `json:"props"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the site_map template into w for cfg. It mirrors the v11
// template: the theme_ads slot, the channel panels (影视/漫画/小说/站点导航 +
// custom navbar) as chip links, and the 最近更新 media list. Every dynamic value
// is escaped contextually by html/template; the theme_ads / lazy_img / paytag
// partials are injected as safe HTML. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	_ = cfg.Props.Normalize()
	r := cfg.Resolvers

	panels := buildPanels(r)

	themeAds := renderThemeAds(r)
	recent := buildRecent(r)

	return tmpl.Execute(w, view{
		ThemeAds:    themeAds,
		Panels:      panels,
		RecentEmpty: len(recent) == 0,
		Recent:      recent,
	})
}

func buildPanels(r *Resolvers) []panelView {
	typeURL := func(t TypeItem) string { return "" }
	navURL := func(route string) string { return "" }
	if r != nil {
		if r.TypeURL != nil {
			typeURL = r.TypeURL
		}
		if r.NavURL != nil {
			navURL = r.NavURL
		}
	}

	vod := []TypeItem(nil)
	if r != nil && r.VodTypes != nil {
		vod = r.VodTypes()
	}
	manga := []TypeItem(nil)
	if r != nil && r.MangaTypes != nil {
		manga = r.MangaTypes()
	}
	art := []TypeItem(nil)
	if r != nil && r.ArtTypes != nil {
		art = r.ArtTypes()
	}

	var panels []panelView

	// 影视栏目.
	vodPanel := panelView{Title: "影视栏目", TitleLang: "string_sec_movie"}
	for _, t := range vod {
		vodPanel.Chips = append(vodPanel.Chips, chipView{Href: typeURL(t), Label: t.TypeName})
	}
	if len(vodPanel.Chips) == 0 {
		vodPanel.EmptyMeta = "暂无栏目"
	}
	panels = append(panels, vodPanel)

	// 漫画栏目 (全部 + manga chips).
	mangaPanel := panelView{Title: "漫画栏目", TitleLang: "site_map_manga"}
	mangaPanel.Chips = append(mangaPanel.Chips, chipView{Href: navURL("manga/index"), Label: "全部", Lang: "string_quanbu"})
	for _, t := range manga {
		mangaPanel.Chips = append(mangaPanel.Chips, chipView{Href: typeURL(t), Label: t.TypeName})
	}
	panels = append(panels, mangaPanel)

	// 小说栏目 (全部 + art chips).
	artPanel := panelView{Title: "小说栏目", TitleLang: "site_map_novel"}
	artPanel.Chips = append(artPanel.Chips, chipView{Href: navURL("art/index"), Label: "全部", Lang: "string_quanbu"})
	for _, t := range art {
		artPanel.Chips = append(artPanel.Chips, chipView{Href: typeURL(t), Label: t.TypeName})
	}
	panels = append(panels, artPanel)

	// 站点导航.
	navPanel := panelView{Title: "站点导航", TitleLang: "string_sec_channels"}
	navPanel.Chips = append(navPanel.Chips,
		chipView{Href: navURL("gbook/index"), Label: "留言", Lang: "string_ly"},
		chipView{Href: navURL("label/rank"), Label: "排行", Lang: "site_map_rank"},
	)
	panels = append(panels, navPanel)

	// custom navbar panels.
	if r != nil && r.CustomNav != nil {
		for _, l := range r.CustomNav() {
			text := strings.TrimSpace(l.Text)
			if text == "" {
				continue
			}
			p := panelView{Title: text, Custom: true}
			kids := make([]NavLink, 0, len(l.Children))
			for _, c := range l.Children {
				if strings.TrimSpace(c.Text) != "" {
					kids = append(kids, c)
				}
			}
			if len(kids) > 0 {
				for _, c := range kids {
					p.Chips = append(p.Chips, customChip(strings.TrimSpace(c.Text), strings.TrimSpace(c.URL)))
				}
			} else {
				p.Chips = append(p.Chips, customChip(text, strings.TrimSpace(l.URL)))
			}
			panels = append(panels, p)
		}
	}

	return panels
}

func customChip(text, url string) chipView {
	abs := strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")
	if url == "" {
		url = "#"
	}
	return chipView{Href: url, Label: text, Abs: abs}
}

func renderThemeAds(r *Resolvers) template.HTML {
	if r == nil || r.ThemeAds == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.ThemeAds(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func buildRecent(r *Resolvers) []mediaView {
	if r == nil || r.RecentItems == nil {
		return nil
	}
	items := r.RecentItems()
	recentURL := func(it RecentItem) string { return "" }
	if r.RecentURL != nil {
		recentURL = r.RecentURL
	}
	out := make([]mediaView, 0, len(items))
	for _, it := range items {
		mv := mediaView{Href: recentURL(it), Title: it.VodName}
		mv.Pic = renderLazyImg(r, it.VodPic, it.VodName)
		mv.PayTag = renderPayTag(r, it)
		out = append(out, mv)
	}
	return out
}

func renderLazyImg(r *Resolvers, pic, name string) template.HTML {
	if r == nil || r.LazyImg == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.LazyImg(&buf, pic, name); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderPayTag(r *Resolvers, it RecentItem) template.HTML {
	if r == nil || r.PayTag == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.PayTag(&buf, it); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
