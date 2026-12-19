// Package aichat renders the lulu (噜噜视频) theme 前台 AI 对话页
// (`GET /ai-chat`, `GET /:lang/ai-chat`, v11 AiChat::show) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. Like the
// sibling lulu homepage, detail and thread packages, it is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/ai_chat/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// # v11 归属（14-ai.md E 节）
//
// v11 的前台对话页是核心页面：`AiChat::show`（路由 `/ai-chat`、
// `/:lang/ai-chat`）用 `ThemeRenderer::render($app, 'ai_chat/index', ...)`
// 渲染 `theme/{active}/html/ai_chat/index.twig`。default 主题有
// `default/html/ai_chat/index.twig`，kanju 主题有 `kanju/html/ai_chat/
// index.twig`（含 issue #1556 的 302 决策）；lulu 主题在 v11 没有自己的
// `ai_chat/index.twig`，因此该页面在 lulu 下回退 JSON（页面矩阵
// page-matrix.tsv 该行「动态/转发/非页面待核」）。本包为 lulu 主题复刻该页
// 的聊天壳，作为 lulu 主题对 `/ai-chat` 的渲染器。
//
// # lulu 与 kanju 的差异
//
// AiSearchEntryService::offRedirect 只在模板包为 kanju 时生效（AI 关闭 302
// 到 /search 并带 wd）；default 与 lulu 等其它主题「总渲染」（不重定向）。
// 因此本包不实现 kanju 的 302 决策，只负责渲染完整聊天壳。页面本身不做
// `ai_search.enabled` 服务端判断（与 default 主题同理）：能渲染时即渲染完整
// 壳，AI 是否可用由接口 `POST /api/ai/chat` 决定（关闭时返回空载荷，前端
// 显示「暂无回答」）。任何请求（含带 HX-Request 的请求）都返回整页 200。
//
// 页面不缓存：不读登录态，Bearer 由前端脚本从本地存储带上；`data-k-chat-*`
// 钩子与 `#aiChatBoot` JSON 岛是渐进增强的交互契约（与 kanju 会话页同一套
// 交互契约），SSR 只负责无 JS 首屏。服务端无法取得 boot 配置等必要数据时，
// 内部页面 API 可用 Error 字段下发一条错误提示，本包渲染为 role="alert" 的
// 降级态（见 ChatPage.Error），首屏仍可读、不崩溃。
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归
//     `templates/lulu/ai_chat/*.html`，本模板尚未进入受信模板集。
//  2. 内部页面 API 需在 lulu 主题命中 /ai-chat、/:lang/ai-chat 时按主题
//     分发到本包 Render，并把 ChatPage 模型 JSON 交给本包。
//  3. /:lang/ai-chat 的 lang 前缀合法性（非启用语言 404）属控制器/解析器
//     职责（v11 AiChat::show 的 abort(404)），本包不判。
//  4. 接口地址 / max_question_chars / ai_chat.ui_* 以 JSON 注入 #aiChatBoot
//     （与 kanju 会话页同形的 Boot 载荷）；lulu 主题原生无
//     `public/theme/lulu/asset/css/ai-chat.css`，首屏引用的聊天样式表沿用
//     kanju 会话页同一份 `/theme/kanju/asset/css/ai-chat.css`（与 lulu
//     ai_chat_thread 切片一致），静态资源装配由整合人按主题目录串行接线。
package aichat

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// chatCSS is the AI chat stylesheet the first screen references. lulu 主题在
// v11 没有自己的 ai-chat.css，本切片与 lulu ai_chat_thread 切片一致，沿用
// kanju 会话页同一份样式表（v11 `{% block page_css %}` 的 ai-chat.css）。
const chatCSS = "/theme/kanju/asset/css/ai-chat.css"

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// I18n is the `ai_chat.ui_*` copy (v11 AiChat::UI_KEYS, 22 keys)。字段顺序与
// v11 键序一致，保证序列化 JSON 稳定。字段不加 omitempty：PHP 始终输出全部
// 22 个键（lang() 缺失时回落到键名，非空串），#aiChatBoot 里的 i18n 对象键
// 集必须与 v11 一致。
type I18n struct {
	NavBrand           string `json:"nav_brand"`
	PromptEmpty        string `json:"prompt_empty"`
	InputPlaceholder   string `json:"input_placeholder"`
	Loading            string `json:"loading"`
	Done               string `json:"done"`
	Intro              string `json:"intro"`
	MatchResults       string `json:"match_results"`
	OnsiteMatches      string `json:"onsite_matches"`
	RelatedLinks       string `json:"related_links"`
	SiteLinks          string `json:"site_links"`
	ExternalLinks      string `json:"external_links"`
	EnrichedTitle      string `json:"enriched_title"`
	SearchFail         string `json:"search_fail"`
	NoAnswer           string `json:"no_answer"`
	InvalidResponse    string `json:"invalid_response"`
	Cancelled          string `json:"cancelled"`
	Stop               string `json:"stop"`
	Send               string `json:"send"`
	CaptchaPlaceholder string `json:"captcha_placeholder"`
	CaptchaSubmit      string `json:"captcha_submit"`
	NavAll             string `json:"nav_all"`
	NavCancel          string `json:"nav_cancel"`
}

// bootConfig is the `#aiChatBoot` payload (v11 `ai_chat|json_encode(15)`)：
// 接口地址、脚本/链接端点、字数上限与 `ai_chat.ui_*` 文案。字段顺序与 v11 的
// `ai_chat` 数组一致。
type bootConfig struct {
	APIURL     string `json:"api_url,omitempty"`
	CaptchaURL string `json:"captcha_url,omitempty"`
	VerifyURL  string `json:"verify_url,omitempty"`
	LoginURL   string `json:"login_url,omitempty"`
	SearchURL  string `json:"search_url,omitempty"`
	MaxChars   int    `json:"max_chars,omitempty"`
	I18n       I18n   `json:"i18n,omitempty"`
}

// bootJSON marshals the #aiChatBoot payload with encoding/json's default HTML
// escaping (< > & become \u003c/\u003e/\u0026) and marks it template.JS so
// html/template does not re-escape it inside the script island. No string value
// can therefore break out of `<script type="application/json" id="aiChatBoot">`.
func bootJSON(apiURL, captchaURL, verifyURL, loginURL, searchURL string, maxChars int, i18n I18n) template.JS {
	b, err := json.Marshal(bootConfig{
		APIURL:     apiURL,
		CaptchaURL: captchaURL,
		VerifyURL:  verifyURL,
		LoginURL:   loginURL,
		SearchURL:  searchURL,
		MaxChars:   maxChars,
		I18n:       i18n,
	})
	if err != nil {
		// bootConfig holds only strings, an int and a string-only struct;
		// marshal cannot fail.
		return template.JS("{}")
	}
	return template.JS(b)
}

// maxCharsOr applies the v11 controller fallback for max_question_chars
// (0 => 8000).
func maxCharsOr(n int) int {
	if n > 0 {
		return n
	}
	return 8000
}

// langOr resolves the <html lang>, falling back to the default language and
// then to zh-Hans (the project default).
func langOr(lang, defaultLang string) string {
	if lang != "" {
		return lang
	}
	if defaultLang != "" {
		return defaultLang
	}
	return "zh-Hans"
}

// ChatPage is the typed model for the lulu theme 前台 AI 对话页 first screen
// (`GET /ai-chat`, `GET /:lang/ai-chat`)。Every field that reaches the browser
// is escaped contextually by html/template; the boot JSON is marshalled with
// encoding/json's default HTML escaping so no string value can break out of the
// #aiChatBoot island. 页面为客户端/登录维度的私有交互数据，不入共享页面缓存。
type ChatPage struct {
	// SiteName is site.name (v11 h1 品牌与 title 后缀).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>；为空时由 TitleOr 推导为
	// "AI 对话 - {site.name}"（v11 kanju index.twig title 块）。
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description（站点级，v11 seo_meta 回退）。
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords（站点级）。
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical: `/ai-chat` 或
	// `/:lang/ai-chat`).
	Canonical string `json:"canonical,omitempty"`
	// Robots is an explicit robots meta directive；为空且 Error 非空时模板
	// 自动输出 noindex（降级态不可收录）。
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 AiChat::show $activeLang).
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// APIURL is the AI chat endpoint (v11 ai_chat.api_url, POST /api/ai/chat).
	APIURL string `json:"api_url,omitempty"`
	// CaptchaURL / VerifyURL / LoginURL / SearchURL are the endpoints the
	// script and links need (v11 ai_chat.captcha_url/verify_url/login_url/
	// search_url).
	CaptchaURL string `json:"captcha_url,omitempty"`
	VerifyURL  string `json:"verify_url,omitempty"`
	LoginURL   string `json:"login_url,omitempty"`
	SearchURL  string `json:"search_url,omitempty"`
	// MaxChars is ai_search.max_question_chars (0 => 8000 fallback).
	MaxChars int `json:"max_chars,omitempty"`
	// I18n is the `ai_chat.ui_*` copy injected into #aiChatBoot.
	I18n I18n `json:"i18n,omitempty"`
	// SuggestChips are the optional server-provided suggestion chips rendered
	// above the composer (v11 data-k-chat-suggest); empty renders no chip rail.
	SuggestChips []string `json:"suggest_chips,omitempty"`

	// Error is the server-side error state (e.g. "AI 对话暂不可用"）。非空时
	// 模板渲染 role="alert" 的降级态并自动输出 noindex；首屏仍可读、不崩溃。
	// 空串表示正常渲染聊天壳。
	Error string `json:"error,omitempty"`
}

// TitleOr returns the document title (v11 "AI 对话 - {site.name}"), or the
// explicit Title, falling back to "AI 对话" when the site name is empty.
func (p ChatPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "AI 对话 - " + p.SiteName
	}
	return "AI 对话"
}

// BrandOr returns the header brand (v11 `{{ site.name }}`), falling back to the
// i18n nav_brand when the site name is empty.
func (p ChatPage) BrandOr() string {
	if p.SiteName != "" {
		return p.SiteName
	}
	return p.I18n.NavBrand
}

// LangOr resolves the <html lang>.
func (p ChatPage) LangOr() string { return langOr(p.Lang, p.DefaultLang) }

// MaxCharsOr returns the input maxlength and boot max_chars (0 => 8000).
func (p ChatPage) MaxCharsOr() int { return maxCharsOr(p.MaxChars) }

// IsError reports whether the page renders the degraded error state instead of
// the normal chat shell (v11 无此态：lulu 主题回退 JSON；本包为 SSR 补的降级
// 态，供内部页面 API 在无法取得必要 boot 数据时下发 Error)。
func (p ChatPage) IsError() bool { return p.Error != "" }

// BootJSON marshals the #aiChatBoot payload to template.JS.
func (p ChatPage) BootJSON() template.JS {
	return bootJSON(p.APIURL, p.CaptchaURL, p.VerifyURL, p.LoginURL, p.SearchURL, p.MaxCharsOr(), p.I18n)
}

// Render executes the lulu theme 前台 AI 对话页 template into w.
func Render(w io.Writer, p ChatPage) error {
	return indexTmpl.Execute(w, p)
}
