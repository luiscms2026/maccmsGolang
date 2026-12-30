// Package vod_detail renders the kanju (看剧) theme video detail page as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/vod/detail.twig + widget/vod_aside_info.twig):
// the first screen — document title/SEO meta, video title and subtitle, the
// player shell, the episode grid, the blurb/detail info and the "继续发现"
// discovery links — is fully server-rendered. The theme's interactive
// behaviors (favorites, playlist picker, theme toggle, comment overlay, the
// player transport and the JS-toggled info panel) are progressive enhancement
// and are rendered here as inert markup (or adapted so the content stays
// readable), so the first screen stays readable without JavaScript.
//
// 待联调 (pending wiring, 未改动公共文件，需整合人串行接线):
//  1. render.Render 的 embed 通配 (internal/render/render.go 中
//     `//go:embed templates/*.html`) 不递归 templates/kanju/vod_detail/*.html，
//     因此本模板尚未进入受信模板集，render.Render 以 "detail.html" 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题影片详情页命中 "miss" 时返回
//     template: "detail.html"（与 render 的 ParseFS 基名一致）并携带本包
//     DetailPage 的 wire 形状。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由 render.Render 直接覆盖到（无需改动本包）。
package vod_detail

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// Render executes the kanju vod detail template into w. Every field that
// reaches the browser is escaped contextually by html/template.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// DetailPage is the typed model for the kanju theme vod detail first screen.
type DetailPage struct {
	// Title is the document <title>; when empty it falls back to the resolved
	// "{name} - {site_name}" (see DocTitle).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// SiteName is the site name used as the title suffix fallback.
	SiteName string `json:"site_name,omitempty"`

	// Vod is the video object (v11 vod).
	Vod Vod `json:"vod"`
	// Type is the primary classification (v11 type), used for the meta line.
	Type Type `json:"type"`

	// Episodes is the resolved first-screen episode list (nid + play URL),
	// already ordered. The grid renders up to 15 entries; EpisodeTotal drives
	// the "共 N 集" count.
	Episodes []Episode `json:"episodes,omitempty"`

	// Discover holds the resolved "继续发现" links (similar/actor/director/
	// genre). Each URL is resolved server-side; an empty URL renders the
	// corresponding non-link placeholder (v11 fallback semantics).
	Discover Discover `json:"discover"`
}

// Vod is the video content shown on the detail page. Director and Actor keep
// the raw comma-separated strings for the blurb/detail text; the discover
// section's resolved links live in Discover.
type Vod struct {
	ID       int64    `json:"id,omitempty"`
	Name     string   `json:"name"`
	Year     string   `json:"year,omitempty"`
	Area     string   `json:"area,omitempty"`
	Director string   `json:"director,omitempty"`
	Actor    string   `json:"actor,omitempty"`
	Content  string   `json:"content,omitempty"` // plain-text synopsis (tags already stripped)
	Hits     string   `json:"hits,omitempty"`
	Pic      string   `json:"pic,omitempty"`
	Lang     string   `json:"lang,omitempty"`
	Remarks  string   `json:"remarks,omitempty"`
	Tags     []string `json:"tags,omitempty"`    // class split on comma, trimmed
	TypeEn   string   `json:"type_en,omitempty"` // fallback type en (v11 _v.type_en)
}

// Type is the primary classification (v11 type) used for the meta line and
// the "同类题材" fallback.
type Type struct {
	En       string `json:"en,omitempty"`
	TypeName string `json:"type_name,omitempty"`
}

// Episode is one episode entry in the first-screen grid. NID is the episode
// number (v11 ep.nid) and URL is the resolved play URL (v11 url_play).
type Episode struct {
	NID int64  `json:"nid"`
	URL string `json:"url,omitempty"`
}

// Discover holds the resolved "继续发现" links. Actors and Director reuse the
// shared page.Item shape ({title,url}); GenreURL is the "同类题材" link.
type Discover struct {
	// SimilarURL is the "找类似这部" AI link (/ai-chat?wd=...); empty means
	// the AI search entry is disabled (v11 ai_search_enabled=false).
	SimilarURL string `json:"similar_url,omitempty"`
	// Actors are resolved actor links (name + actor detail URL), up to 2
	// rendered.
	Actors []page.Item `json:"actors,omitempty"`
	// Director is the resolved director search link; an empty Title renders
	// the "相关导演" placeholder.
	Director page.Item `json:"director"`
	// GenreURL is the resolved "同类题材" type link; empty falls back to /vod.
	GenreURL string `json:"genre_url,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// DocTitle returns the document title: the explicit Title, or "{name} -
// {site_name}" when SiteName is present, else just the video name — the v11
// `{% block title %}{{ _title }} - {{ site.name }}{% endblock %}` shape. A
// missing name falls back to the v11 "视频详情" placeholder (错误态/空态).
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Vod.DisplayName()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// FirstNID returns the first episode's number, defaulting to 1 for the
// player's "第 N 集" chip (v11 _first_ep.nid|default(1)).
func (p DetailPage) FirstNID() int64 {
	if len(p.Episodes) > 0 && p.Episodes[0].NID > 0 {
		return p.Episodes[0].NID
	}
	return 1
}

// EpisodeTotal returns the resolved episode count ("共 N 集").
func (p DetailPage) EpisodeTotal() int {
	return len(p.Episodes)
}

// MetaLine joins type_name/year/area/lang and the episode count (or remarks)
// with " · ", mirroring vod_aside_info.twig's _meta_parts join.
func (p DetailPage) MetaLine() string {
	var parts []string
	if p.Type.TypeName != "" {
		parts = append(parts, p.Type.TypeName)
	}
	if s := p.Vod.Year; s != "" && s != "0" {
		parts = append(parts, s)
	}
	if s := p.Vod.Area; s != "" && s != "0" {
		parts = append(parts, s)
	}
	if s := p.Vod.Lang; s != "" && s != "0" {
		parts = append(parts, s)
	}
	if n := p.EpisodeTotal(); n > 0 {
		parts = append(parts, "全"+strconv.Itoa(n)+"集")
	} else if p.Vod.Remarks != "" {
		parts = append(parts, p.Vod.Remarks)
	}
	return strings.Join(parts, " · ")
}

// DisplayName returns the video name, or the v11 "视频详情" placeholder when
// the name is empty (detail.twig `_v.name|default('视频详情')`). This is the
// 错误态/空态 fallback for the document title and the watch header.
func (v Vod) DisplayName() string {
	if v.Name != "" {
		return v.Name
	}
	return "视频详情"
}

// DetailLabel returns the video name, or the v11 "详情" label when empty
// (vod_aside_info.twig `_v.name|default(T.t('watch_detail', lang))`). This is
// the 错误态/空态 fallback for the blurb title and info panel heading.
func (v Vod) DetailLabel() string {
	if v.Name != "" {
		return v.Name
	}
	return "详情"
}

// Subtitle joins the non-empty year/area parts (v11 _sub).
func (v Vod) Subtitle() string {
	var parts []string
	for _, s := range []string{v.Year, v.Area} {
		if s != "" && s != "0" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// ActorShow normalizes the comma/，-separated actor string to " / " (v11
// _actor_show), used in the detail info panel.
func (v Vod) ActorShow() string {
	return strings.NewReplacer("，", " / ", ",", " / ").Replace(v.Actor)
}
