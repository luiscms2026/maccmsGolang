// Package vod_detail renders the lulu (噜噜视频) theme vod detail page as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. Like the
// sibling lulu homepage package (templates/lulu), it is not yet wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html), so the internal page API must either render through this
// package directly or the shared renderer must learn to dispatch by theme and
// page — that wiring is pending integration (待联调).
//
// Faithful to v11 theme/lulu/html/vod/detail.twig: the document title/SEO
// metadata (keywords, description, Open Graph and Twitter cards), the detail
// header (back/search/share), the content section, the poster/intro split
// (title, summary, tags, play button, prev/next siblings), the icon/banner/
// inserted ads and the "相关推荐" grid (including its twelve-card empty-state
// skeleton) are all rendered server-side. The theme's dark-mode toggle and
// popup-close inline scripts are progressive enhancement and are intentionally
// absent here so the first screen stays readable without JavaScript.
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 renders vod.content via `|raw` (trusted stored HTML); the Go renderer
//     escapes it so the no-JS first screen cannot inject markup. Every other
//     field is escaped contextually by html/template.
//
//  2. URL generation (url_vod/url_play/url_type) is owned by the D05 url_rule
//     service in the server module (server/service/ssr/urlrule), which this
//     standalone ssr module cannot import. The render slice therefore accepts
//     provider-resolved links (PlayHref, MoreHref, Sibling.Href,
//     RelatedItem.Href/URL) and only applies v11's own fallback chain
//     (`…|default('#')`) when they are absent; it never invents a URL scheme.
//     The raw IDs (Vod.ID, Sibling.ID, RelatedItem.ID) are still carried so
//     the provider-side JSON contract is complete.
//
// JSON-LD structured data is intentionally omitted: D05 domain note H.3 marks
// whether structured data must land this round as a pending author decision.
package vod_detail

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

// detailTmpl parses the embedded template with the helpers the v11 detail
// template needs that html/template does not provide natively: a bounded range
// for the empty-state placeholder skeleton, the inserted-ad position rule, the
// image-bearing ad filter and a small integer add for 1-based card numbers.
var detailTmpl = template.Must(template.New("detail.html").Funcs(template.FuncMap{
	// seq returns the 0-based positions [0, n) used to render the v11
	// empty-related placeholder skeleton (twelve cards). It mirrors Twig's
	// `for i in 1..12` loop without leaking an unbounded range into the
	// template; callers derive the 1-based card number with add.
	"seq": func(n int) []int {
		if n < 0 {
			n = 0
		}
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out
	},
	// add is the bounded integer add used for the 1-based empty-state card
	// numbers (v11 `相关推荐 {{ i }}`, i in 1..12).
	"add": func(a, b int) int { return a + b },
	// imageAds filters an ad list to the rows that carry an image, reproducing
	// v11's `|filter(a => a.image|default("") != "")` for the icon/banner/
	// insert slots (rows without an image are not rendered as cards).
	"imageAds": imageAds,
	// insertAdAfter returns the inserted ad to render after the 0-based
	// related position i, reproducing v11's loop.index in [2,4,7,9] rule with
	// the {2:0,4:1,7:2,9:3} index mapping and wraparound over InsertAds.
	"insertAdAfter": insertAdAfter,
}).ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the lulu theme vod detail first screen.
// Every field that reaches the browser is escaped contextually by html/template
// except Vod.Content, which is a documented, escaped divergence from v11's
// `|raw` (see the package comment).
type DetailPage struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11: lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 seo_ai.title). When empty, DocTitle
	// falls back to "{name}[_detail_name] - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig _sm_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig _sm_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (also fed to og:url when set).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// DetailName is the SEO title suffix (v11 theme('seos').detail_name),
	// appended as "_detail_name" between the vod name and the site suffix.
	DetailName string `json:"detail_name,omitempty"`
	// TypeName is the type display name (v11 type.name), used for the
	// empty-state related category fallback; empty defaults to "推荐".
	TypeName string `json:"type_name,omitempty"`

	// MoreHref is the back/"更多" target: the type list link (v11 _more_href),
	// defaulting to "/vod" in the template when empty.
	MoreHref string `json:"more_href,omitempty"`

	// Vod is the detail vod row.
	Vod Vod `json:"vod"`

	// PlayHref is the "立即播放" link (v11 url_play(id, sid, nid)); empty
	// renders "#" exactly like v11's `_id ? url_play(...) : '#'`.
	PlayHref string `json:"play_href,omitempty"`

	// Prev and Next are the adjacent vods (v11 prev_vod/next_vod). A nil Prev
	// renders the "暂无更多" placeholder; a nil Next renders nothing.
	Prev *Sibling `json:"prev,omitempty"`
	Next *Sibling `json:"next,omitempty"`

	// Related is the same-category related list (v11 related/discover_related);
	// RelatedList truncates it to the v11 slice(0, 24) cap at render time.
	Related []RelatedItem `json:"related,omitempty"`

	// IconAds/BannerAds/InsertAds are the server-rendered ad slots (v11
	// 详情_图标轮播 / 详情_相关视频横幅 / 详情_插入广告). Rows without an image
	// are filtered out at render time, mirroring v11's `|filter(image != "")`.
	IconAds   []AdItem `json:"icon_ads,omitempty"`
	BannerAds []AdItem `json:"banner_ads,omitempty"`
	InsertAds []AdItem `json:"insert_ads,omitempty"`
}

// Vod is the detail vod row. Tags is the already-resolved tag list (the
// provider resolves tags/classes/tag/class into trimmed, non-empty labels;
// TagList caps the render at 8, mirroring v11's `_tags|slice(0, 8)`).
type Vod struct {
	ID       int64  `json:"id"`
	Name     string `json:"name,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	// Content is the plot text; escaped on render (v11 uses |raw).
	Content  string   `json:"content,omitempty"`
	Blurb    string   `json:"blurb,omitempty"`
	Director string   `json:"director,omitempty"`
	Actor    string   `json:"actor,omitempty"`
	Year     string   `json:"year,omitempty"`
	Area     string   `json:"area,omitempty"`
	Remarks  string   `json:"remarks,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

// Sibling is an adjacent vod (previous/next). Href is the provider-resolved
// url_vod(ID); ID is carried so the provider-side contract is complete.
type Sibling struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
	Href string `json:"href,omitempty"`
}

// RelatedItem is one card in the 相关推荐 grid. Href/URL are the raw v11
// `it.href`/`it.url` fallback chain; the provider resolves `url_vod(ID)` into
// Href. ID is carried for contract completeness.
type RelatedItem struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name,omitempty"`
	Title    string   `json:"title,omitempty"`
	Pic      string   `json:"pic,omitempty"`
	PicThumb string   `json:"pic_thumb,omitempty"`
	Href     string   `json:"href,omitempty"`
	URL      string   `json:"url,omitempty"`
	Category string   `json:"category,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

// AdItem is one server-rendered ad card (icon/banner/insert slot).
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
	Image string `json:"image,omitempty"`
}

// Title returns the vod display name, falling back to v11's "视频详情".
func (v Vod) Title() string {
	if v.Name != "" {
		return v.Name
	}
	return "视频详情"
}

// Poster returns the poster URL: pic, else pic_thumb, else "" (the template
// then renders the server-side placeholder).
func (v Vod) Poster() string {
	if v.Pic != "" {
		return v.Pic
	}
	return v.PicThumb
}

// TagList returns up to 8 tags (v11 `_tags|slice(0, 8)`). The cap is applied
// at render time so Render stays faithful even when the caller passes more.
func (v Vod) TagList() []string {
	return limitStrings(v.Tags, 8)
}

// Author returns the first director (comma-split, trimmed), falling back to the
// first actor — v11 detail.twig's _author block.
func (v Vod) Author() string {
	if a := firstPart(v.Director); a != "" {
		return a
	}
	return firstPart(v.Actor)
}

// YearArea joins the non-empty year and area with " · " (v11 _ya block,
// filtering empty/"0" values).
func (v Vod) YearArea() string {
	var parts []string
	if v.Year != "" && v.Year != "0" {
		parts = append(parts, v.Year)
	}
	if v.Area != "" && v.Area != "0" {
		parts = append(parts, v.Area)
	}
	return strings.Join(parts, " · ")
}

// Summary composes the intro line: 作者：… · year·area · remarks, each part
// omitted when empty (v11 _summary_bits block).
func (v Vod) Summary() string {
	var bits []string
	if a := v.Author(); a != "" {
		bits = append(bits, "作者："+a)
	}
	if ya := v.YearArea(); ya != "" {
		bits = append(bits, ya)
	}
	if v.Remarks != "" {
		bits = append(bits, v.Remarks)
	}
	return strings.Join(bits, " · ")
}

// DisplayName returns the related card title: Name, else Title, else ""
// (v11 `it.name|default(it.title|default(""))`).
func (r RelatedItem) DisplayName() string {
	if r.Name != "" {
		return r.Name
	}
	return r.Title
}

// Poster returns the related card image URL: pic, else pic_thumb, else "".
func (r RelatedItem) Poster() string {
	if r.Pic != "" {
		return r.Pic
	}
	return r.PicThumb
}

// Link returns the related card href following v11's fallback chain
// `it.href|default(it.url|default('#'))`; url_vod(ID) is resolved by the
// provider into Href (see the package comment).
func (r RelatedItem) Link() string {
	if r.Href != "" {
		return r.Href
	}
	if r.URL != "" {
		return r.URL
	}
	return "#"
}

// TagList returns up to 2 tags (v11 `_rtags|slice(0, 2)`).
func (r RelatedItem) TagList() []string {
	return limitStrings(r.Tags, 2)
}

// RelatedList returns up to 24 related items (v11 `_related|slice(0, 24)`).
// The cap is applied at render time so Render stays faithful even when the
// caller passes more.
func (p DetailPage) RelatedList() []RelatedItem {
	if len(p.Related) <= 24 {
		return p.Related
	}
	return p.Related[:24]
}

// DocTitle returns the document title: the explicit Title when set, otherwise
// "{name}[_detail_name] - {site}" (v11 title block), falling back to the bare
// name when SiteName is empty.
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Vod.Title()
	if p.DetailName != "" {
		name += "_" + p.DetailName
	}
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// SearchHref builds the tag search link, reproducing v11 url_search({wd})
// which emits /search?wd=<urlencoded>.
func (p DetailPage) SearchHref(wd string) string {
	if wd == "" {
		return "/search"
	}
	return "/search?wd=" + url.QueryEscape(wd)
}

// imageAds returns only the ad rows that carry an image (v11's
// `|filter(a => a.image|default("") != "")`).
func imageAds(ads []AdItem) []AdItem {
	if len(ads) == 0 {
		return nil
	}
	out := make([]AdItem, 0, len(ads))
	for _, a := range ads {
		if a.Image != "" {
			out = append(out, a)
		}
	}
	return out
}

// insertAdAfter selects the inserted ad shown after related position i
// (0-based), returning nil when i+1 is not 2/4/7/9 or ads is empty.
func insertAdAfter(i int, ads []AdItem) *AdItem {
	if len(ads) == 0 {
		return nil
	}
	// v11: loop.index in [2,4,7,9], index map {2:0,4:1,7:2,9:3}, wraparound.
	ord := map[int]int{2: 0, 4: 1, 7: 2, 9: 3}
	idx, ok := ord[i+1]
	if !ok {
		return nil
	}
	return &ads[idx%len(ads)]
}

// limitStrings truncates s to at most n leading elements (nil-safe, matches
// v11 slice semantics of returning the whole list when it is shorter than n).
func limitStrings(s []string, n int) []string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n]
}

// firstPart returns the text up to the first comma, trimmed (Twig's
// `split(',')|first|trim`).
func firstPart(s string) string {
	if i := strings.IndexByte(s, ','); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// Render executes the lulu vod detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
