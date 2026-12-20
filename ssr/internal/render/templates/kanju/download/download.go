// Package download renders the kanju (看剧) theme 应用下载页 (`/download`,
// v11 `Entry::download()` at plugin/kanjutheme/controller/Entry.php:22, theme
// kanju/html/public/download.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11: the document shell, SEO metadata (title = 「应用下载 -
// site.name」 via T.t('dl_nav', lang), site-level description/keywords,
// canonical /download with hreflang alternates), the header bar, the
// <h1> 应用下载 heading, the banner1 ad slot, the subtitle, the
// per-platform download cards (Android / iOS) and the install-tips section are
// all rendered server-side. The download links come from the theme's
// 主题呈现 site_card (`apk_android_url` falling back to `apk_url`, and
// `apk_ios_url`); a platform whose URL is not configured is hidden, and when
// neither platform is configured the page renders the v11 muted "未配置"
// (dl_na) cards. The heading/subtitle/button text are overridable via the
// theme's `app_dl` key (`title`/`subtitle`/`btn`); when empty they fall back to
// the zh-Hans i18n defaults (dl_title / dl_sub / dl_btn).
//
// The v11 shell's theme toggle, i18n-routing inline scripts and htmx
// navigation are progressive enhancement (Alpine.js in the Go rewrite, D1b) and
// are intentionally absent here so the first screen stays readable and
// navigable without any <script>. The `data-k-theme-ads` attribute is an inert
// markup hook, not executable JavaScript.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and a same-package Render entrypoint.
// Every field that reaches the browser is escaped contextually by html/template.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/kanju/download/*`，
//     因此本模板尚未进入受信模板集，`render.Render` 查不到它。
//  2. 前台内部页面 API 命中 /download 的 "miss" 时，须返回本包的 Page 形状
//     （site_name/title/keywords/description/canonical/robots/lang/alternates/
//     heading/subtitle/button_label/android_url/ios_url/banner_ads 及可选的
//     error），并由整合人把该页型分派到本包 Render。
//  3. `/download` 与 `/:lang/download` 的路由/注册/菜单接线不属本卡
//     （卡面禁止改公共注册）。
//  4. 多语言 i18n 标签（安卓手机/iOS/可下载/未配置/安装说明/四条提示等）当前
//     按 zh-Hans 出厂值固化（与其余 kanju 切片一致），由内部页面 API 在
//     多语言站点解析后覆盖；本切片只提供 zh-Hans 默认与 app_dl 三字段覆盖。
//  5. banner1 广告位数据（theme_ads.twig slot 'banner1'，limit 1）由内部页面
//     API 经 ThemeAdsService 解析后注入 BannerAds；本切片只做受信、转义的服务
//     端渲染与 data-k-theme-ads 钩子。
package download

import (
	"embed"
	"html/template"
	"io"
)

//go:embed download.html
var downloadFS embed.FS

// downloadTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "download.html" is the name the internal
// page API must put in page.Model.Template once the render embed glob includes
// templates/kanju/download/*.html.
var downloadTmpl = template.Must(template.ParseFS(downloadFS, "download.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultNavTitle is T.t('dl_nav', 'zh-Hans') — the document <title> label
	// (「应用下载」) used by download.twig's `{% block title %}`.
	DefaultNavTitle = "应用下载"
	// DefaultHeading is T.t('dl_title', 'zh-Hans') — the <h1> fallback
	// (`_title = app_dl.title | default(dl_title)`).
	DefaultHeading = "应用下载"
	// DefaultSubtitle is T.t('dl_sub', 'zh-Hans') — the subtitle fallback
	// (`_sub = app_dl.subtitle | default(dl_sub)`).
	DefaultSubtitle = "在手机上继续追你想看的内容。"
	// DefaultButton is T.t('dl_btn', 'zh-Hans') — the download button label
	// fallback (`_btn = app_dl.btn | default(dl_btn)`).
	DefaultButton = "下载"
	// DefaultAndroid is T.t('dl_android', 'zh-Hans').
	DefaultAndroid = "安卓手机"
	// DefaultIOS is T.t('dl_ios', 'zh-Hans').
	DefaultIOS = "iOS"
	// DefaultOK is T.t('dl_ok', 'zh-Hans') — the available badge.
	DefaultOK = "可下载"
	// DefaultNA is T.t('dl_na', 'zh-Hans') — the not-configured badge.
	DefaultNA = "未配置"
	// DefaultAndroidDesc is T.t('dl_android_d', 'zh-Hans').
	DefaultAndroidDesc = "适用于 Android 8 及以上手机，安装包格式 APK。"
	// DefaultIOSDesc is T.t('dl_ios_d', 'zh-Hans').
	DefaultIOSDesc = "iOS 全新自签版本，按页面指引安装。"
	// DefaultTipsTitle is T.t('dl_tips_title', 'zh-Hans').
	DefaultTipsTitle = "安装说明"
	// DefaultBack is T.t('page_back', 'zh-Hans') — the header back link label.
	DefaultBack = "返回"
	// DefaultErrorText is the controlled page error placeholder used when the
	// internal page API surfaces a content load failure.
	DefaultErrorText = "加载失败，请稍后重试"
)

// Page is the typed model for the kanju 应用下载页 first screen. Every field
// that reaches the browser is escaped contextually by html/template. The
// resolved SEO fields and the site_card/app_dl download data are produced by
// the internal page API before rendering (the SSR process never talks to
// business storage).
type Page struct {
	// SiteName is site.name — the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> (v11 seo_ai.title). When empty,
	// DocumentTitle falls back to "应用下载 - {site}".
	Title string `json:"title,omitempty"`
	// NavTitle is the document <title> label (v11 dl_nav). Empty defaults to
	// DefaultNavTitle (「应用下载」).
	NavTitle string `json:"nav_title,omitempty"`
	// Heading is the <h1> text (v11 app_dl.title). Empty defaults to
	// DefaultHeading (「应用下载」).
	Heading string `json:"heading,omitempty"`
	// Subtitle is the subtitle line (v11 app_dl.subtitle). Empty defaults to
	// DefaultSubtitle.
	Subtitle string `json:"subtitle,omitempty"`
	// ButtonLabel is the download button label (v11 app_dl.btn). Empty defaults
	// to DefaultButton (「下载」).
	ButtonLabel string `json:"button_label,omitempty"`
	// Description is the SEO meta description (v11 site-level description
	// fallback; this page has no item/type-specific SEO text).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 site-level keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /download or
	// /{lang}/download).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (optional; kanju does not force
	// noindex on this page).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// AndroidURL is the Android APK download link (v11 site_card
	// `apk_android_url` falling back to `apk_url`).
	AndroidURL string `json:"android_url,omitempty"`
	// IOSURL is the iOS download link (v11 site_card `apk_ios_url`).
	IOSURL string `json:"ios_url,omitempty"`
	// BannerAds is the banner1 ad slot data (v11 theme_ads.twig slot 'banner1',
	// `limit: 1`). When empty the banner block is omitted.
	BannerAds []AdItem `json:"banner_ads,omitempty"`
	// Error is an optional whole-page error state (role=alert) that replaces
	// the download content. The shared SSR handler's own 4xx/5xx error page is
	// separate; this field is for a page the internal API resolves but cannot
	// render (for example a transient dependency failure).
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// AdItem is one server-rendered banner1 ad row (v11 ad_slot_rows('banner1')).
// URL is the ad target, Label the accessible fallback text (v11 note → 广告),
// Image the media URL.
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
	Image string `json:"image,omitempty"`
}

// Render executes the kanju 应用下载页 template into w.
func Render(w io.Writer, p Page) error {
	return downloadTmpl.Execute(w, p)
}

// DocumentTitle returns the document <title>: the explicit Title (seo_ai.title)
// when set, otherwise "{nav_title} - {site.name}" (v11 `{% block title %}
// dl_nav - site.name`), falling back to the bare nav title when SiteName is
// empty.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.NavTitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// NavTitleOr returns the document-title label, defaulting to DefaultNavTitle.
func (p Page) NavTitleOr() string {
	if p.NavTitle != "" {
		return p.NavTitle
	}
	return DefaultNavTitle
}

// HeadingOr returns the <h1> text, defaulting to DefaultHeading.
func (p Page) HeadingOr() string {
	if p.Heading != "" {
		return p.Heading
	}
	return DefaultHeading
}

// SubtitleOr returns the subtitle line, defaulting to DefaultSubtitle.
func (p Page) SubtitleOr() string {
	if p.Subtitle != "" {
		return p.Subtitle
	}
	return DefaultSubtitle
}

// ButtonOr returns the download button label, defaulting to DefaultButton.
func (p Page) ButtonOr() string {
	if p.ButtonLabel != "" {
		return p.ButtonLabel
	}
	return DefaultButton
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// HasError reports whether the whole-page error state should render instead of
// the download content.
func (p Page) HasError() bool { return p.Error != "" }

// ErrorOr returns the error message, defaulting to DefaultErrorText.
func (p Page) ErrorOr() string {
	if p.Error != "" {
		return p.Error
	}
	return DefaultErrorText
}

// HasAndroid reports whether an Android download link is configured.
func (p Page) HasAndroid() bool { return p.AndroidURL != "" }

// HasIOS reports whether an iOS download link is configured.
func (p Page) HasIOS() bool { return p.IOSURL != "" }

// HasDownload reports whether at least one platform link is configured
// (v11 _has: the android URL is set, or the ios URL is set).
func (p Page) HasDownload() bool { return p.HasAndroid() || p.HasIOS() }

// HasBoth reports whether both platform links are configured (drives the
// v11 `k-dl__grid--two` vs `k-dl__grid--one` class).
func (p Page) HasBoth() bool { return p.HasAndroid() && p.HasIOS() }

// AdList returns at most one banner1 ad row (v11 theme_ads.twig `limit: 1`).
func (p Page) AdList() []AdItem {
	if len(p.BannerAds) > 1 {
		return p.BannerAds[:1]
	}
	return p.BannerAds
}
