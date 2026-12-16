// Package aichat renders the default theme's 前台 AI 找片对话页
// (`GET /ai-chat` and `GET /:lang/ai-chat`, v11 AiChat::show) as a
// server-side first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/ai_chat/index.twig + layout/base.twig):
// the page is a pure theme layer. The first screen — document shell, the SEO
// title (`ai_chat.ui_nav_brand - site.name`), canonical and hreflang
// alternates, and the chat shell (header, 全部 link, empty prompt, input form)
// — is fully server-rendered and readable without JavaScript. The chat
// interaction itself is progressive enhancement driven by
// public/theme/default/js/ai-chat.js, which reads the boot configuration
// (interface URL, max_question_chars and the `ai_chat.ui_*` copy) from the
// `#aiChatBoot` JSON island and POSTs questions to `api_url` (POST /api/ai/chat).
//
// The page never performs an `ai_search.enabled` server-side check (v11: the
// page always renders; when AI search is disabled the API returns an empty
// payload and the page shows 暂无回答). There is no htmx fragment form — every
// request, including one carrying `HX-Request`, returns the full page (200).
// The page is not cached (it reads no login state server-side; the Bearer is
// attached by the script from local storage).
//
// The directory is named "default/ai_chat" (mirroring the theme id and page
// id); the package is named aichat (directory names must not contain a Go
// keyword, and underscore-free package names match the sibling vod_show/vodshow
// convention).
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

// ChatPage is the typed model for the default theme 前台 AI 找片对话页 first
// screen. Every field that reaches the browser is escaped contextually by
// html/template; the boot JSON is marshalled with encoding/json's default HTML
// escaping so no string value can break out of the `#aiChatBoot` island.
type ChatPage struct {
	// SiteName is site.name, used as the <title> suffix (v11
	// `ai_chat.ui_nav_brand - site.name`) and the title fallback.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the active URL language (v11 AiChat::show $activeLang); the URL
	// prefix is the single authority, not Accept-Language or a cookie.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical: `/ai-chat` or
	// `/:lang/ai-chat`).
	Canonical string `json:"canonical,omitempty"`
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
	// MaxChars is ai_search.max_question_chars (0 => the v11 controller's 8000
	// fallback).
	MaxChars int `json:"max_chars,omitempty"`
	// I18n is the `ai_chat.ui_*` copy injected into #aiChatBoot.
	I18n I18n `json:"i18n,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// I18n is the `ai_chat.ui_*` copy (v11 AiChat::UI_KEYS, 22 keys). Field order
// matches the v11 key order so the marshalled JSON is stable.
type I18n struct {
	NavBrand           string `json:"nav_brand,omitempty"`
	PromptEmpty        string `json:"prompt_empty,omitempty"`
	InputPlaceholder   string `json:"input_placeholder,omitempty"`
	Loading            string `json:"loading,omitempty"`
	Done               string `json:"done,omitempty"`
	Intro              string `json:"intro,omitempty"`
	MatchResults       string `json:"match_results,omitempty"`
	OnsiteMatches      string `json:"onsite_matches,omitempty"`
	RelatedLinks       string `json:"related_links,omitempty"`
	SiteLinks          string `json:"site_links,omitempty"`
	ExternalLinks      string `json:"external_links,omitempty"`
	EnrichedTitle      string `json:"enriched_title,omitempty"`
	SearchFail         string `json:"search_fail,omitempty"`
	NoAnswer           string `json:"no_answer,omitempty"`
	InvalidResponse    string `json:"invalid_response,omitempty"`
	Cancelled          string `json:"cancelled,omitempty"`
	Stop               string `json:"stop,omitempty"`
	Send               string `json:"send,omitempty"`
	CaptchaPlaceholder string `json:"captcha_placeholder,omitempty"`
	CaptchaSubmit      string `json:"captcha_submit,omitempty"`
	NavAll             string `json:"nav_all,omitempty"`
	NavCancel          string `json:"nav_cancel,omitempty"`
}

// Boot is the `#aiChatBoot` payload (v11 `ai_chat|json_encode(15)`): the
// interface URL, the script/link endpoints, the max question chars and the
// `ai_chat.ui_*` copy. Field order matches v11's `ai_chat` array.
type Boot struct {
	APIURL     string `json:"api_url,omitempty"`
	CaptchaURL string `json:"captcha_url,omitempty"`
	VerifyURL  string `json:"verify_url,omitempty"`
	LoginURL   string `json:"login_url,omitempty"`
	SearchURL  string `json:"search_url,omitempty"`
	MaxChars   int    `json:"max_chars,omitempty"`
	I18n       I18n   `json:"i18n,omitempty"`
}

// boot assembles the #aiChatBoot payload from the page model.
func (p ChatPage) boot() Boot {
	return Boot{
		APIURL:     p.APIURL,
		CaptchaURL: p.CaptchaURL,
		VerifyURL:  p.VerifyURL,
		LoginURL:   p.LoginURL,
		SearchURL:  p.SearchURL,
		MaxChars:   p.MaxCharsOr(),
		I18n:       p.I18n,
	}
}

// BootJSON marshals the #aiChatBoot payload to JSON with encoding/json's
// default HTML escaping (`<`/`>`/`&` become \u003c/\u003e/\u0026) and marks it
// template.JS so html/template does not re-escape it inside the script island.
// No string value can therefore break out of the
// `<script type="application/json" id="aiChatBoot">` element.
func (p ChatPage) BootJSON() template.JS {
	b, err := json.Marshal(p.boot())
	if err != nil {
		// Boot holds only strings and ints; marshal cannot fail.
		return template.JS("{}")
	}
	return template.JS(b)
}

// TitleOr returns the document title (v11 `ai_chat.ui_nav_brand - site.name`),
// falling back to the site name when the brand is empty so no dangling " - "
// is emitted.
func (p ChatPage) TitleOr() string {
	if p.I18n.NavBrand != "" {
		if p.SiteName != "" {
			return p.I18n.NavBrand + " - " + p.SiteName
		}
		return p.I18n.NavBrand
	}
	return p.SiteName
}

// LangOr returns the <html lang>, falling back to the default language and
// then to zh-Hans (the project default).
func (p ChatPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// MaxCharsOr returns the input maxlength and boot max_chars, applying the v11
// controller fallback (0 => 8000).
func (p ChatPage) MaxCharsOr() int {
	if p.MaxChars > 0 {
		return p.MaxChars
	}
	return 8000
}

// Render executes the default theme 前台 AI 找片对话页 template into w.
func Render(w io.Writer, p ChatPage) error {
	return indexTmpl.Execute(w, p)
}
