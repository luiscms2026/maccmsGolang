// Package userpopedom renders the default theme 会员中心「我的权限」page
// (`GET /user/popedom`, v11 `UserGroupPage::popedom()`,
// theme/default/html/user/popedom.twig + _user_layout.twig) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/popedom.twig + _user_layout.twig,
// driven by app/web/controller/UserGroupPage.php::popedom()): the first screen
// — document shell, title (我的权限 - site.name), the member-center left nav,
// the `.m-nav` back header, the 基本资料/修改资料/我的权限 tab row, the
// permission legend (有权限/无权限 icons) and the category permission tree
// (top-level `types` with `children`, each node rendering one 有/无 permission
// badge per action) — is fully server-rendered and readable without
// JavaScript. The v11 left-nav toggle and the permission legend's tooltip
// behaviour are progressive enhancement driven by JavaScript and are
// intentionally absent here (no <script>, no javascript: URLs), so the first
// screen stays inert-but-readable without JS.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — matching acceptance
//     G08 (member pages render without page.canonical).
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package likewise performs no
//     cache read/write; render.Render itself is stateless.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href
// attributes. The only dynamic fields are the type names (text-escaped), the
// nav labels/links (attribute/text-escaped) and the action keys (only the five
// v11 keys list/detail/play/down/trysee are recognized; any other key falls
// back to itself, attribute-escaped). The SSR module and the server module are
// separate Go modules; the internal page API adapter maps v11
// `baseEnvelope()['types']` (TypeService::publicTree + UserGroupPage::popedomFor)
// into this Page.
//
// The directory is named "default/html-user-popedom-twig" (mirroring the theme
// id and the twig path html/user/popedom.twig); "default" is a Go reserved
// keyword, so the package is named userpopedom.
package userpopedom

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed popedom.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "popedom.html"))

// DefaultTitle is the v11 member-center sub-page title for 我的权限
// (`theme_lang('title_user_popedom', '我的权限')` in popedom.twig).
const DefaultTitle = "我的权限"

// actionLabels mirrors the v11 popedom.twig `_labels` map: the server-rendered
// Chinese label for each permission action. The keys are the fixed v11 action
// names (UserGroupPage::ACTIONS); unknown keys fall back to the key itself.
var actionLabels = map[string]string{
	"list":   "列表页",
	"detail": "内容页",
	"play":   "播放页",
	"down":   "下载页",
	"trysee": "试看",
}

// actionLangKeys mirrors the v11 popedom.twig `_langkeys` map: the i18n key
// rendered into the client-side data-lang attribute. Unknown keys fall back to
// the key itself (v11 `_langkeys[action]|default(action)`).
var actionLangKeys = map[string]string{
	"list":   "page_type",
	"detail": "page_detail",
	"play":   "page_play",
	"down":   "page_down",
	"trysee": "try_see",
}

// PopedomAction is one permission entry for a type (v11 `type.popedom` entry
// `action => allowed`). The internal page API adapter must emit the actions in
// the fixed v11 order list/detail/play/down/trysee (UserGroupPage::ACTIONS),
// truncated to the node's max action count by mid (1 → all five, 2/12 → the
// first three, otherwise the first two), so the rendered order is deterministic.
type PopedomAction struct {
	// Key is the v11 action name (list/detail/play/down/trysee).
	Key string `json:"key"`
	// Allowed is the v11 groupAllows() result for this action on this type.
	Allowed bool `json:"allowed"`
}

// Label returns the server-rendered Chinese action label (v11
// `_labels[action]|default(action)`).
func (a PopedomAction) Label() string {
	if s, ok := actionLabels[a.Key]; ok {
		return s
	}
	return a.Key
}

// LangKey returns the i18n key for the data-lang attribute (v11
// `_langkeys[action]|default(action)`).
func (a PopedomAction) LangKey() string {
	if s, ok := actionLangKeys[a.Key]; ok {
		return s
	}
	return a.Key
}

// TypeNode is one node in the public category tree (v11
// TypeService::publicTree() row + the per-node popedom computed by
// UserGroupPage::popedomFor()). Children are one level deep, matching the v11
// template's `type.children` loop.
type TypeNode struct {
	// ID is the category id (v11 type.id).
	ID int64 `json:"id,omitempty"`
	// MID is the category module id (v11 type.mid: 1 video, 2 article,
	// 12 manga, ...), the driver of the max action count.
	MID int `json:"mid,omitempty"`
	// Name is the category display name (v11 type.name).
	Name string `json:"name,omitempty"`
	// Popedom is the ordered permission list for this node (v11 type.popedom).
	Popedom []PopedomAction `json:"popedom,omitempty"`
	// Children are the sub-categories (v11 type.children), each with its own
	// Name and Popedom.
	Children []TypeNode `json:"children,omitempty"`
}

// Page is the typed model for the default theme 我的权限 first screen. Every
// field that reaches the browser is escaped contextually by html/template. It
// has no Canonical field — see the package doc.
type Page struct {
	// SiteName is site.name, the <title> suffix (v11 title block
	// `{{ user_title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty it is derived
	// as "我的权限 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 lang). Empty means the default
	// language; a non-empty Lang drives the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`
	// Types is the category permission tree (v11 `types`).
	Types []TypeNode `json:"types,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the permission tree (the SSR must not
	// leak internal failure details to the browser).
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "我的权限 - {SiteName}" (v11 title block).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle + " - " + p.SiteName
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// Render executes the default theme 我的权限 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "popedom.html", p)
}
