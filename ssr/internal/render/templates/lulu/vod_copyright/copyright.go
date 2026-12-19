// Package vod_copyright renders the lulu (噜噜视频) theme 版权提示页 (copyright
// notice page, `/vod/copyright/{id}`) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/lulu/html/vod/copyright.twig, which extends
// lulu/html/_generic/detail.twig and imports lulu/html/widget/i18n.twig): the
// template only sets `page_title = T.t('pt_vod_detail', lang)` ("视频详情" in
// zh-Hans) and does NOT override the generic detail shell's `detail_extra`
// block. The generic shell reads its content from
// `item|detail|art|manga|topic|actor|role|live|website`, none of which the
// copyright controller (app/web/controller/Vod.php:208) passes — it passes
// `vod`/`type`/`copyright`/`page`/`site`/`lang`. So, unlike the default theme
// (theme/default/html/vod/copyright.twig, which renders
// `【vod.name】copyright.notice` plus a 3-second jump), the lulu theme renders
// an EMPTY detail shell: the k-page bar (back link + "视频详情") and a
// k-detail cover/body with only the placeholder poster and the "视频详情"
// heading. No year/area/remarks/classes/blurb/content and no related list are
// present, because the generic shell's `_it` is empty.
//
// The copyright payload (notice / jump_url / wait_seconds) and the video name
// therefore do NOT appear in the lulu body — this is the v11 theme's actual
// behavior (B02: 以 v11 实际存在的行为为准), not a missing feature. The SEO
// meta description/keywords still come from the video via seo_meta.twig
// (`vod.blurb`/`vod.content`/`vod.seo_des`, `vod.seo_key`/`vod.tags`); those
// are resolved upstream into Description/Keywords, never built here.
//
// URLs are never built by this package. v11 `page.canonical` is `/vod/{id}`
// (app/web/controller/Vod.php:235); it is expected pre-resolved in Canonical,
// with VodID supplying a `/vod/{id}` fallback when Canonical is empty. Unlike
// kanju, the lulu `_generic/detail.twig` back link is a plain `href="/"`
// (with a `data-k-safe-back` progressive-enhancement hook) rather than
// `javascript:history.back()`, so the JavaScript-free first screen renders the
// home link directly, with no adaptation needed.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配 (internal/render/render.go 中
//     `//go:embed templates/*.html`) 不递归 templates/lulu/vod_copyright/*.html，
//     因此本模板尚未进入受信模板集，render.Render 以 "copyright.html" 查不到它。
//  2. 前台内部页面 API 需在 lulu 主题 `/vod/copyright/{id}` 命中 "miss" 时返回
//     template: "copyright.html"（与 render 的 ParseFS 基名一致）并携带本包
//     CopyrightPage 的 wire 形状。
//  3. lulu 主题不渲染 `copyright.notice`/`copyright.jump_url`（与 default 主题
//     不同），是忠实复现 v11 的主题差异；若后续要展示提示文案，需在整合人接线时
//     另行决策，本组件不擅自增补。
//  4. 占位海报资产 URL 采用 lulu 内建包前缀 `/theme/lulu/asset`（与
//     lulu/vod_show、lulu/type_index 同口径）；实际服务路径由整合人装配。
package vod_copyright

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed copyright.html
var copyrightFS embed.FS

// copyrightTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "copyright.html" is the name the
// internal page API must put in page.Model.Template once the render embed glob
// includes templates/lulu/vod_copyright/*.html.
var copyrightTmpl = template.Must(template.ParseFS(copyrightFS, "copyright.html"))

// defaultBarTitle is the v11 `T.t('pt_vod_detail', lang)` label for zh-Hans
// (theme/lulu/html/widget/i18n.twig:694). The page matrix currently only
// enables zh-Hans, so the fixed label is faithful; a Lang field is still
// carried on the model for the <html lang> attribute.
const defaultBarTitle = "视频详情"

// defaultBackHref is the v11 lulu `_generic/detail.twig` back link target:
// `href="/"` (home). Unlike kanju (`javascript:history.back()` adapted to
// /vod), the lulu shell already points back to the site root, so the
// JavaScript-free first screen can use it directly.
const defaultBackHref = "/"

// placeholderPoster is the server-rendered poster placeholder. v11 uses
// `asset('images/placeholder/poster-1.svg')`, resolved against the built-in
// lulu pack as `/theme/lulu/asset/images/placeholder/poster-1.svg` (same
// convention as lulu/vod_show and lulu/type_index). The SSR process does not
// resolve theme asset packs, so it emits the stable asset path.
const placeholderPoster = "/theme/lulu/asset/images/placeholder/poster-1.svg"

// CopyrightPage is the typed model for the lulu theme vod copyright first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// SiteName/Title/Description/Keywords/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page) plus the keywords meta the lulu
// seo_meta.twig emits. The internal page API is expected to populate
// Description/Keywords/Canonical before returning this model; the body is the
// empty generic detail shell (no video fields are rendered).
type CopyrightPage struct {
	// SiteName is the document-title fallback suffix. v11 lulu title block
	// joins `_title` with `_doc_site`, where `_doc_site` prefers
	// `lulu_brand.name` over `site.name`; the page API pre-resolves that
	// brand/site name into this field.
	SiteName string `json:"site_name,omitempty"`
	// Title is a pre-resolved document <title>; empty falls back to
	// "视频详情 - {site_name}" / "视频详情" (v11 title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta from
	// vod.blurb/content, pre-resolved upstream).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta from vod.seo_key/tags,
	// pre-resolved upstream).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL; empty falls back to /vod/{id} from
	// VodID (v11 page.canonical = '/vod/' . id).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// VodID is the content id; when Canonical is empty it supplies the
	// /vod/{id} canonical fallback (v11 page.canonical).
	VodID int64 `json:"vod_id,omitempty"`
}

// BarTitle returns the k-page bar title — the i18n key pt_vod_detail
// (zh-Hans "视频详情"), v11 `T.t('pt_vod_detail', lang)`.
func (p CopyrightPage) BarTitle() string { return defaultBarTitle }

// BackHref returns the back link target. v11 lulu `_generic/detail.twig`
// renders `href="/"` (home); it is already JavaScript-free and needs no
// adaptation.
func (p CopyrightPage) BackHref() string { return defaultBackHref }

// PlaceholderPoster returns the server-rendered poster placeholder path (v11
// `asset('images/placeholder/poster-1.svg')` resolved against the built-in
// lulu pack). The lulu copyright page always renders the placeholder cover
// because the generic detail shell's `_it.pic` is empty.
func (p CopyrightPage) PlaceholderPoster() string { return placeholderPoster }

// DocTitle returns the document title: the pre-resolved Title, else the fixed
// "视频详情" joined with the site name (v11 lulu title block `_title - _doc_site`
// where `_title` is the empty-name fallback `page_title`), then "视频详情"
// alone.
func (p CopyrightPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultBarTitle + " - " + p.SiteName
	}
	return defaultBarTitle
}

// CanonicalValue returns the canonical URL: the pre-resolved Canonical, else
// the /vod/{id} fallback derived from VodID, else "" (no canonical link).
func (p CopyrightPage) CanonicalValue() string {
	if p.Canonical != "" {
		return p.Canonical
	}
	if p.VodID > 0 {
		return "/vod/" + strconv.FormatInt(p.VodID, 10)
	}
	return ""
}

// Render executes the lulu vod copyright template into w. Every field that
// reaches the browser is escaped contextually by html/template.
func Render(w io.Writer, p CopyrightPage) error {
	return copyrightTmpl.Execute(w, p)
}
