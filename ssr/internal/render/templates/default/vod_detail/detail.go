// Package voddetail renders the default theme's 影片详情 (vod detail) page as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/vod/detail.twig + widget/rating.twig +
// widget/poster_type_slot.twig + SocialMeta): the first screen (title, meta,
// poster, vod name/sub, year/area/classes, status, persons, blurb, 剧情介绍,
// 播放列表, 下载列表, 分集剧情, 演员表) is fully server-rendered. The
// theme's interactive rating buttons, 猜你喜欢/相关推荐 (fetch), 喜欢/收藏/
// 分享 actions, comments and counters are progressive enhancement and are
// intentionally absent here so the first screen stays readable without JS.
//
// URLs are never built by this package: play/down/actor/vod links arrive
// pre-resolved in the model (the site's url_rule is owned by the server's
// D05 UrlRuleService). The only fixed route is 分集剧情 `/plot/:id`, which v11
// documents as having no url_rule template.
package voddetail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the default theme vod detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail-specific data lives in Vod and
// Actors. The internal page API is expected to populate Title/Description/
// Canonical and the pre-resolved URLs before returning this model.
type DetailPage struct {
	// SiteName is the site.name used as the <title> fallback suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (seo_ai.title, else vod.name +
	// detail_name suffix + " - " + site.name).
	Title string `json:"title,omitempty"`
	// DetailName is the v11 seos.detail_name suffix applied between the vod
	// name and the site name when the document title is not pre-resolved by
	// the internal page API (v11 `vod.name ~ '_' ~ detail_name`).
	DetailName string `json:"detail_name,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (also og:url).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Vod is the vod entity rendered on the detail page.
	Vod Vod `json:"vod"`

	// Actors is the 演员表 cast list (with pics and links), distinct from
	// Vod.Persons.Actor which holds the 主演 name list.
	Actors []Actor `json:"actors,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TitleOr returns the resolved document title, falling back to the vod name
// joined with the site name (v11 title block), then the site name alone.
func (p DetailPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Vod.Name
	if p.DetailName != "" {
		name += "_" + p.DetailName
	}
	if name != "" {
		if p.SiteName != "" {
			return name + " - " + p.SiteName
		}
		return name
	}
	return p.SiteName
}

// Vod is the vod entity rendered on the detail page.
type Vod struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Sub  string `json:"sub,omitempty"`
	Pic  string `json:"pic,omitempty"`
	Year string `json:"year,omitempty"`
	Area string `json:"area,omitempty"`
	// Classes is the vod classification list (v11 vod.classes).
	Classes []string `json:"classes,omitempty"`
	// Remarks is the vod status remark; empty renders 已完结.
	Remarks string `json:"remarks,omitempty"`
	Blurb   string `json:"blurb,omitempty"`
	// Content is the 剧情介绍 rich text; rendered as escaped plain text.
	Content string  `json:"content,omitempty"`
	Score   float64 `json:"score,omitempty"`
	// ScoreNum is the number of people who rated (v11 vod.score_num).
	ScoreNum int `json:"score_num,omitempty"`

	// PlayURL / DownURL are the pre-resolved 立即播放 / 下载观看 links (first
	// play/down source's first episode), computed by the internal page API via
	// the site's url_rule (default /play/{id}/{sid}/{nid}.html and
	// /down/{id}/{sid}/{nid}.html).
	PlayURL string `json:"play_url,omitempty"`
	DownURL string `json:"down_url,omitempty"`

	// AccessRestricted is v11 vod.access_restricted: the play/download URLs are
	// hidden for this identity (member-group / password / points unlock).
	AccessRestricted bool `json:"access_restricted,omitempty"`
	Points           int  `json:"points,omitempty"`
	PointsPlay       int  `json:"points_play,omitempty"`
	TryseeMinutes    int  `json:"trysee_minutes,omitempty"`

	Persons     Persons      `json:"persons,omitempty"`
	PlaySources []PlaySource `json:"play_sources,omitempty"`
	DownSources []DownSource `json:"down_sources,omitempty"`
	Plots       []Plot       `json:"plots,omitempty"`
}

// StatusOr returns the status remark, defaulting to 已完结 (v11
// `vod.remarks ?: '已完结'`).
func (v Vod) StatusOr() string {
	if v.Remarks != "" {
		return v.Remarks
	}
	return "已完结"
}

// ClassesText joins the vod classes with spaces (v11 vod.classes|join(' ')).
func (v Vod) ClassesText() string { return strings.Join(v.Classes, " ") }

// ActorText joins the 主演 name list with 、.
func (v Vod) ActorText() string { return strings.Join(v.Persons.Actor, "、") }

// DirectorText joins the 导演 name list with 、.
func (v Vod) DirectorText() string { return strings.Join(v.Persons.Director, "、") }

// WriterText joins the 编剧 name list with 、.
func (v Vod) WriterText() string { return strings.Join(v.Persons.Writer, "、") }

// DetailPlots returns the first 4 plots (v11 `plots|slice(0, 4)`), filling an
// empty plot name with 第N集 (v11 `plot.name|default('第'~loop.index~'集')`).
// The page template renders this slice instead of the raw Plots field so the
// detail first screen matches v11's truncation and fallback exactly.
func (v Vod) DetailPlots() []Plot {
	n := len(v.Plots)
	if n > 4 {
		n = 4
	}
	out := make([]Plot, n)
	for i := 0; i < n; i++ {
		out[i] = v.Plots[i]
		if out[i].Name == "" {
			out[i].Name = fmt.Sprintf("第%d集", i+1)
		}
	}
	return out
}

// Persons groups the vod people by role.
type Persons struct {
	Actor    []string `json:"actor,omitempty"`
	Director []string `json:"director,omitempty"`
	Writer   []string `json:"writer,omitempty"`
}

// PlaySource is one play line (线路) with its episodes.
type PlaySource struct {
	SID      int       `json:"sid"`
	ShowName string    `json:"show_name,omitempty"`
	From     string    `json:"from,omitempty"`
	Episodes []Episode `json:"episodes,omitempty"`
}

// Name returns the display name, falling back to From (v11
// `show_name|default(from)`).
func (s PlaySource) Name() string {
	if s.ShowName != "" {
		return s.ShowName
	}
	return s.From
}

// DownSource is one download line (线路).
type DownSource struct {
	SID      int       `json:"sid"`
	ShowName string    `json:"show_name,omitempty"`
	Episodes []Episode `json:"episodes,omitempty"`
}

// Episode is one play/download episode with its pre-resolved URL.
type Episode struct {
	NID  int    `json:"nid"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// Plot is one 分集剧情 entry.
type Plot struct {
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Actor is one 演员表 entry.
type Actor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Pic  string `json:"pic,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Render executes the default theme vod detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
