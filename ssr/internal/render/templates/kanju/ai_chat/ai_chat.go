// Package aichat renders the kanju (看剧) theme 前台 AI 对话页 — the chat
// landing page (`GET /ai-chat`, `GET /:lang/ai-chat`, v11 AiChat::show) and the
// session/thread page (`GET /ai-chat/:id`, v11 AiChat::thread → kanjutheme
// AiSearch::session) — as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// models, the embedded html/templates and the render entrypoints. It is not
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// # kanju 与 default 的差异（14-ai.md E 节，issue #1556，类别 3）
//
// 与 default/v10 兼容主题“页面总是渲染”不同，kanju 在 AI 关闭时不出 AI 壳，
// 而是把访客导向普通搜索（v11 AiSearchEntryService）。这两个 302 决策由本包
// 以纯函数暴露（OffRedirect / SessionRedirect），供内部页面 API 在解析时调用：
//
//   - ai_search.enabled=false 时，/ai-chat 与 /ai-chat/:id 一律 302 到
//     /search；/ai-chat 会把 ?wd=（也认 ?q=）带上，/ai-chat/:id 不带 wd。
//   - ai_search.enabled=true 但 responses_enabled=false（会话不落库）时，
//     /ai-chat/:id 302 到 /ai-chat。
//   - 两者都不是 kanju 主题时（本包只为 kanju 主题服务，主题分发在调用方），
//     或开关允许时，返回空串表示照常渲染。
//
// 页面本身不做 ai_search.enabled 服务端判断（default 主题同理）：能渲染时即
// 渲染完整壳，AI 是否可用由接口 `POST /api/ai/chat` 决定（关闭时返回空载荷，
// 前端显示“暂无回答”）。任何请求（含带 HX-Request 的请求）都返回整页 200。
// 页面不缓存：不读登录态，Bearer 由前端脚本从本地存储带上；会话页为客户端/
// 登录维度的私有数据，不入共享页面缓存。
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归
//     `templates/kanju/ai_chat/*.html`，本模板尚未进入受信模板集。
//  2. 内部页面 API 需在 kanju 主题命中 /ai-chat、/:lang/ai-chat、/ai-chat/:id
//     时：先按 OffRedirect/SessionRedirect 判定，非空则返回
//     `{kind:"redirect", status:302, location:<target>}`；否则返回本包
//     ChatPage/SessionPage 模型 JSON，并按主题分发到本包 Render/RenderSession。
//  3. /:lang/ai-chat 与 /:lang/ai-chat/:id 的 lang 前缀合法性（非启用语言 404）
//     属控制器/解析器职责（v11 AiChat::show/thread 的 abort(404)），本包不判。
//  4. 会话失效态（id 格式不对 / 不存在 / 非本人）的 HTTP 404 状态码由解析器
//     根据 SessionPage.IsNotFound() 设置（v11 AiSearch::session `$response->code(404)`）。
//  5. 接口地址 / max_question_chars / ai_chat.ui_* 以 JSON 注入 #aiChatBoot
//     （与 default 主题同形的 Boot 载荷）；kanju 模板原生的 data-k-chat-* 钩子
//     与全局 app.js 依赖不在此 SSR 首屏内（见下）。
package aichat

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"net/url"
	"strings"
)

//go:embed index.html session.html
var tmplFS embed.FS

var (
	indexTmpl   = template.Must(template.ParseFS(tmplFS, "index.html"))
	sessionTmpl = template.Must(template.ParseFS(tmplFS, "session.html"))
)

// Asset CSS/JS paths for the kanju theme (v11 asset('css/ai-chat.css')).
const (
	// chatCSS is the kanju AI chat stylesheet (v11 `{% block page_css %}`).
	chatCSS = "/theme/kanju/asset/css/ai-chat.css"
)

// Path constants for the kanju routes (v11 langPrefix + 路径)。
const (
	searchPath = "/search"
	chatPath   = "/ai-chat"
)

// Config is the minimal ai_search / lang configuration the kanju AI chat entry
// needs to reproduce the issue #1556 redirects (14-ai.md E 节 kanju 差异)。只
// 暴露两个布尔开关与默认语言，不携带其它配置。
type Config struct {
	// Enabled mirrors ai_search.enabled.
	Enabled bool
	// ResponsesEnabled mirrors ai_search.responses_enabled。会话只有在
	// Enabled && ResponsesEnabled 时才落库（v11 sessionsEnabled()）。
	ResponsesEnabled bool
	// DefaultLang mirrors lang.default，用于从跳转目标剥掉默认语言前缀
	// （v11 langPrefix）。
	DefaultLang string
}

// OffRedirect returns the redirect target for GET /ai-chat when the kanju theme
// must not render the AI shell (v11 AiSearchEntryService::offRedirect): when
// ai_search.enabled is false the page 302-redirects to /search, carrying the
// `wd` (falling back to `q`) query parameter when present. It returns "" when
// the page should render normally (AI search enabled).
//
// lang is the active URL language: empty or equal to Config.DefaultLang means
// no language prefix; a non-default language yields a "/{lang}" prefix.
func OffRedirect(cfg Config, lang, wd, q string) string {
	if cfg.Enabled {
		return ""
	}
	w := strings.TrimSpace(wd)
	if w == "" {
		w = strings.TrimSpace(q)
	}
	return searchURL(lang, cfg.DefaultLang, w)
}

// SessionRedirect returns the redirect target for GET /ai-chat/:id (v11
// AiSearchEntryService::sessionRedirect): when ai_search.enabled is false the
// page 302-redirects to /search (without wd); when AI search is enabled but
// responses_enabled is false (no persisted sessions) it 302-redirects to
// /ai-chat. It returns "" when the session page should render normally.
//
// lang is the raw URL language prefix (empty for the default language).
func SessionRedirect(cfg Config, lang string) string {
	if !cfg.Enabled {
		return searchURL(lang, cfg.DefaultLang, "")
	}
	if !cfg.ResponsesEnabled {
		return langPrefix(lang, cfg.DefaultLang) + chatPath
	}
	return ""
}

// searchURL builds the /search redirect target with the language prefix and an
// optional RFC 3986 `wd` query parameter (v11 AiSearchEntryService::searchUrl).
func searchURL(lang, defaultLang, wd string) string {
	u := langPrefix(lang, defaultLang) + searchPath
	wd = strings.TrimSpace(wd)
	if wd == "" {
		return u
	}
	return u + "?" + rfc3986Query("wd", wd)
}

// langPrefix returns the language prefix for a non-default active language, or
// "" for the default language (v11 AiSearchEntryService::langPrefix).
func langPrefix(lang, defaultLang string) string {
	if lang == "" || lang == defaultLang {
		return ""
	}
	return "/" + lang
}

// rfc3986Query builds a single-pair RFC 3986 query string. Go's
// url.QueryEscape uses application/x-www-form-urlencoded (space → '+'), while
// PHP's http_build_query with the PHP_QUERY_RFC3986 flag encodes the space as
// %20; normalizing '+' back to %20 matches v11 byte-for-byte.
func rfc3986Query(key, value string) string {
	return url.QueryEscape(key) + "=" + strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// I18n is the `ai_chat.ui_*` copy (v11 AiChat::UI_KEYS, 22 keys)。字段顺序与
// v11 键序一致，保证序列化 JSON 稳定。控制器对三套主题注入同一组键。字段不
// 加 omitempty：PHP 始终输出全部 22 个键（lang() 缺失时回落到键名，非空串），
// #aiChatBoot 里的 i18n 对象键集必须与 v11 一致。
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

// ChatPage is the typed model for the kanju theme 前台 AI 对话页 first screen
// (`GET /ai-chat`, `GET /:lang/ai-chat`)。Every field that reaches the browser
// is escaped contextually by html/template; the boot JSON is marshalled with
// encoding/json's default HTML escaping so no string value can break out of the
// #aiChatBoot island.
type ChatPage struct {
	// SiteName is site.name (v11 h1 brand `{{ site.name }}` 与 title 后缀).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty it is derived as
	// "AI 对话 - {site.name}" (v11 `{% block title %}AI 对话 - {{ site.name }}`).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description（站点级，v11 seo_meta 回退到
	// site_config().description，经 meta_text(150) 截断后由解析器传入）。
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords（站点级，v11 seo_meta 回退到
	// site_config().keywords）。
	Keywords string `json:"keywords,omitempty"`
	// Lang is the active URL language (v11 AiChat::show $activeLang).
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is an explicit robots meta directive；为空且 Error 非空时模板自动
	// 输出 noindex（降级态不可收录）。
	Robots string `json:"robots,omitempty"`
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

	// Error is the server-side error state（如 "AI 对话暂不可用"）。非空时模板
	// 渲染 role="alert" 的降级态并自动输出 noindex；首屏仍可读、不崩溃。空串
	// 表示正常渲染聊天壳。kanju 在 v11 无此态（AI 关闭走 OffRedirect 302、正常
	// 时总是渲染聊天壳），本态供内部页面 API 在无法取得必要 boot 数据时下发。
	Error string `json:"error,omitempty"`
}

// TitleOr returns the document title (v11 kanju title block
// "AI 对话 - {site.name}"), falling back to "AI 对话" when the site name is
// empty.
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
// the normal chat shell. kanju 在 v11 无此态（AI 关闭走 OffRedirect 302、正常
// 时总是渲染聊天壳），本态为 SSR 补的降级态，供内部页面 API 在无法取得必要
// boot 数据时下发 Error（与 lulu 主题 ai_chat 切片一致）。
func (p ChatPage) IsError() bool { return p.Error != "" }

// BootJSON marshals the #aiChatBoot payload to template.JS.
func (p ChatPage) BootJSON() template.JS {
	return bootJSON(p.APIURL, p.CaptchaURL, p.VerifyURL, p.LoginURL, p.SearchURL, p.MaxCharsOr(), p.I18n)
}

// Render executes the kanju theme 前台 AI 对话页 template into w.
func Render(w io.Writer, p ChatPage) error {
	return indexTmpl.Execute(w, p)
}

// SessionPage is the typed model for the kanju theme AI 会话详情页 first screen
// (`GET /ai-chat/:id`)。会话为客户端/登录维度的私有数据，不入共享页面缓存。
type SessionPage struct {
	// SiteName is site.name (v11 h1 与 title 回退).
	SiteName string `json:"site_name,omitempty"`
	// Lang is the active URL language.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default.
	DefaultLang string `json:"default_lang,omitempty"`
	// Canonical is the canonical URL (optional; sessions are private).
	Canonical string `json:"canonical,omitempty"`

	// APIURL / CaptchaURL / VerifyURL / LoginURL / SearchURL / MaxChars / I18n
	// are the same `ai_chat` boot config injected into #aiChatBoot so the
	// session can continue the conversation.
	APIURL     string `json:"api_url,omitempty"`
	CaptchaURL string `json:"captcha_url,omitempty"`
	VerifyURL  string `json:"verify_url,omitempty"`
	LoginURL   string `json:"login_url,omitempty"`
	SearchURL  string `json:"search_url,omitempty"`
	MaxChars   int    `json:"max_chars,omitempty"`
	I18n       I18n   `json:"i18n,omitempty"`

	// SessionID is the thread id (v11 session_id, thr_…).
	SessionID string `json:"session_id,omitempty"`
	// SessionOK marks a resolved session owned by the current visitor (v11
	// session_ok). When false the page renders the "这段对话已结束" fallback and
	// IsNotFound() reports true (HTTP 404, v11 AiSearch::session).
	SessionOK bool `json:"session_ok,omitempty"`
	// SessionTitle is the thread title (v11 session.title); used as the header
	// brand and <title> when non-empty.
	SessionTitle string `json:"session_title,omitempty"`
	// SeedQuestion is the autoboot seed question (v11 data-k-chat-seed-question):
	// the single user message of a fresh session, rendered server-side as a
	// visible user bubble so the first screen is readable without JS.
	SeedQuestion string `json:"seed_question,omitempty"`
	// AutoBoot mirrors v11 data-k-chat-autoboot (single user message present).
	AutoBoot bool `json:"auto_boot,omitempty"`
}

// DocTitle resolves the session document <title> (v11 session title block:
// "{session.title 或 这段对话已结束} - {site.name}").
func (p SessionPage) DocTitle() string {
	head := "这段对话已结束"
	if p.SessionOK && p.SessionTitle != "" {
		head = p.SessionTitle
	}
	if p.SiteName != "" {
		return head + " - " + p.SiteName
	}
	return head
}

// BarTitle resolves the header brand (v11 `_ok && session.title ? session.title
// : site.name`).
func (p SessionPage) BarTitle() string {
	if p.SessionOK && p.SessionTitle != "" {
		return p.SessionTitle
	}
	return p.SiteName
}

// LangOr resolves the <html lang>.
func (p SessionPage) LangOr() string { return langOr(p.Lang, p.DefaultLang) }

// MaxCharsOr returns the composer maxlength and boot max_chars (0 => 8000).
func (p SessionPage) MaxCharsOr() int { return maxCharsOr(p.MaxChars) }

// BootJSON marshals the #aiChatBoot payload to template.JS.
func (p SessionPage) BootJSON() template.JS {
	return bootJSON(p.APIURL, p.CaptchaURL, p.VerifyURL, p.LoginURL, p.SearchURL, p.MaxCharsOr(), p.I18n)
}

// IsNotFound reports whether the resolver must answer HTTP 404 (v11
// AiSearch::session 对失效态 `$response->code(404)`：id 格式不对 / 不存在 /
// 不属于当前访客)。本包只渲染失效态壳，状态码由解析器设置（待联调）。
func (p SessionPage) IsNotFound() bool {
	return !p.SessionOK
}

// RenderSession executes the kanju theme AI 会话详情页 template into w.
func RenderSession(w io.Writer, p SessionPage) error {
	return sessionTmpl.Execute(w, p)
}
