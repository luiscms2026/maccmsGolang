// Package ai_chat_thread renders the default (默认站) theme 前台 AI 会话详情页
// (`GET /ai-chat/:id`, `GET /:lang/ai-chat/:id`, v11 AiChat::thread) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. Like the sibling
// default theme packages, it is not yet wired into the shared render package
// (render.Render drives the minimal page.Model against templates/*.html), so
// the internal page API must render through this package directly — that wiring
// is pending integration (待联调). It does not touch any public template,
// registry, route or shared model.
//
// # v11 归属（14-ai.md E 节）
//
// v11 的会话详情页是 kanjutheme 插件的页面：`AiChat::thread`（路由
// `/ai-chat/:id`、`/:lang/ai-chat/:id`）把请求转给
// `plugin\kanjutheme\controller\AiSearch::session`
// （`app/web/controller/AiChat.php:94`），它用 `ThemeRenderer::render(...)`
// 渲染 `kanju/html/ai_chat/session.twig`。default 主题在 v11 没有自己的
// `ai_chat/session` 模板（`theme/default/html/ai_chat/` 仅 `index.twig`），
// 因此本包按该 twig 的会话页内容复刻，作为 default 主题对 `/ai-chat/:id` 的
// 渲染器：会话正常态（k-ais/k-chat 聊天壳、消息列表、composer）、会话失效态
// （「这段对话已结束」）都由服务端渲染，首屏无需 JavaScript 即可读。
//
// # default 与 kanju 的差异（issue #1556）
//
// AiSearchEntryService::sessionRedirect 只在模板包为 kanju 时生效（AI 关闭
// 302 到 /search、responses_enabled=false 302 到 /ai-chat）；default 与
// lulu 等其它主题「总渲染」（不重定向）。因此本包不实现 kanju 的 302 决策，
// 只负责渲染：会话有效时渲染聊天壳，无效时渲染失效态（IsNotFound() 报告 404，
// 由解析器/内部页面 API 设置 HTTP 状态码）。页面也不做 `ai_search.enabled`
// 服务端判断（v11 契约：关闭时接口返回空载荷，页面显示「暂无回答」）。
//
// # 交互契约
//
// 会话页的交互契约与 v11 session.twig 一致，是 `data-k-chat-*` 钩子 + 消费方
// JS（非 Alpine.js），与已审 lulu（F00430）/kanju（F00429）同页型一致。SSR
// 只负责无 JS 首屏：`data-k-chat-*` 钩子与 `#aiChatBoot` JSON 岛是渐进增强，
// 会话为客户端/登录维度的私有数据，不入共享页面缓存（14-ai.md E 节）。本包
// 不读登录态，Bearer/客户端身份由前端脚本从本地存储带上。
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归本包模板，尚未进入受信模板集。
//  2. 内部页面 API 需在 default 主题命中 /ai-chat/:id、/:lang/ai-chat/:id 时
//     分发到本包 Render，并按 ThreadPage.IsNotFound() 设置 HTTP 404。
//  3. /:lang/ai-chat/:id 的 lang 前缀合法性（非启用语言 404）属控制器/解析器
//     职责（v11 AiChat::thread 的 abort(404)），本包不判。
package ai_chat_thread

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
)

//go:embed thread.html
var threadFS embed.FS

var threadTmpl = template.Must(template.ParseFS(threadFS, "thread.html"))

// I18n is the `ai_chat.ui_*` copy (v11 AiChat::UI_KEYS, 22 keys)。字段顺序与
// v11 键序一致，保证序列化 JSON 稳定。字段不加 omitempty：PHP 始终输出全部 22
// 个键（lang() 缺失时回落到键名，非空串），#aiChatBoot 里的 i18n 对象键集必须
// 与 v11 一致，供会话继续对话时使用。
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

// ThreadPage is the typed model for the default theme 前台 AI 会话详情页 first
// screen (`GET /ai-chat/:id`)。Every field that reaches the browser is escaped
// contextually by html/template; the boot JSON is marshalled with encoding/json's
// default HTML escaping so no string value can break out of the #aiChatBoot
// island. 会话为客户端/登录维度的私有数据，不入共享页面缓存。
type ThreadPage struct {
	// SiteName is site.name (v11 页头回退与 title 后缀).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>。为空时由 DocTitle 推导为
	// "{session.title 或 这段对话已结束} - {site.name}"。
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description（站点级，v11 seo_meta.twig 的
	// site.description 回退；会话为私有数据，无逐会话 SEO 描述）。
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords（站点级）。
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL（可选；会话为私有数据）。
	Canonical string `json:"canonical,omitempty"`
	// Robots is an explicit robots meta directive；为空且会话失效时模板自动
	// 输出 noindex（v11 session.twig head_extra）。
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 AiChat::thread $lang).
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`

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

// DocTitle resolves the document <title> (v11 session title block:
// "{session.title 或 这段对话已结束} - {site.name}"), or the explicit Title.
func (p ThreadPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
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
func (p ThreadPage) BarTitle() string {
	if p.SessionOK && p.SessionTitle != "" {
		return p.SessionTitle
	}
	return p.SiteName
}

// LangOr resolves the <html lang>.
func (p ThreadPage) LangOr() string { return langOr(p.Lang, p.DefaultLang) }

// MaxCharsOr returns the composer maxlength and boot max_chars (0 => 8000).
func (p ThreadPage) MaxCharsOr() int { return maxCharsOr(p.MaxChars) }

// BootJSON marshals the #aiChatBoot payload to template.JS.
func (p ThreadPage) BootJSON() template.JS {
	return bootJSON(p.APIURL, p.CaptchaURL, p.VerifyURL, p.LoginURL, p.SearchURL, p.MaxCharsOr(), p.I18n)
}

// IsNotFound reports whether the resolver must answer HTTP 404 (v11
// AiSearch::session 对失效态 `$response->code(404)`：id 格式不对 / 不存在 /
// 不属于当前访客)。本包只渲染失效态壳，状态码由解析器设置（待联调）。
func (p ThreadPage) IsNotFound() bool {
	return !p.SessionOK
}

// Render executes the default theme 前台 AI 会话详情页 template into w.
func Render(w io.Writer, p ThreadPage) error {
	return threadTmpl.Execute(w, p)
}
