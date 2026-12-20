// Package ai renders the lulu (噜噜视频) theme AI 中心 page (`GET /ai`, v11
// Ai::index, theme/lulu/html/ai/index.twig, page-matrix row `lulu GET /ai →
// Ai/index`) as a server-side, JavaScript-free first screen with Alpine.js
// progressive enhancement.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/lulu/ai/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// # v11 归属
//
// The lulu AI 中心 is a plugin page (D07 lulutheme): route `GET /ai` is
// registered by LuluThemePlugin (plugin/lulutheme/LuluThemePlugin.php:115) and
// dispatched to `Ai::index` (plugin/lulutheme/controller/Ai.php:28), which
// renders `theme/lulu/html/ai/index.twig` with tool_id/tool/tool_online/view/
// tools/cases/price. The tool directory is demo-local (`demoTools` returns the
// single 文生图 tool id 43); showcase cases come from plugin config `ai_cases`
// and are empty unless configured. A tool id outside ONLINE_TOOL_IDS (or in
// OFFLINE_TOOL_IDS) resolves offline and renders the 不存在/已下线 state.
//
// # 无 JS 首屏与 Alpine.js
//
// The document shell (lang/title/description/canonical/robots), the AI 中心
// intro (brand + tool menu button) and the showcase cases (title/prompt/original/
// result media, all server-rendered) and the empty/offline states are all
// server-rendered. The tool-menu dropdown and the case carousel (indicator
// paging + auto-rotation) are Alpine.js progressive enhancement on a deferred
// `/theme/lulu/js/alpine.min.js` script, mirroring the sibling lulu label/rank
// slice; the first screen stays readable and navigable without JavaScript.
//
// # 空态 / 错误态
//
// Three non-happy first screens are server-rendered and readable without JS:
// the offline state (v11 `tool_online` false → "这个 AI 工具不存在或已下线"),
// the empty-cases state ("还没有案例"), and the controlled failure state
// (Page.Error non-empty, e.g. the page API could not resolve the tool/cases)
// which suppresses all normal content and renders role=alert.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配不递归 templates/lulu/ai/*.html，本模板尚未
//     进入受信模板集。
//  2. 内部页面 API 需在 lulu 主题命中 /ai 时按主题分发到本包 Render。
//  3. 图片 URL（case.original/result/thumb）与 case.create_href 需由页面 API
//     经 url_rule/img_url 预解析后下发（本包不持业务库与 url_rule 引擎）。
//  4. lulu-ai.js 交互脚本与 lulu-ai.css 静态资产装配属整合层，SSR 只负责无 JS
//     首屏；本切片用 deferred Alpine 提供工具菜单与案例轮播的渐进增强。
package ai

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultView is the v11 Ai::index view fallback (tools).
	defaultView = "tools"
	// defaultToolID is the v11 demo tool id (文生图, 43).
	defaultToolID = "43"
	// defaultToolName is the v11 ui_ai_image_name zh-Hans copy.
	defaultToolName = "AI 生图"
	// defaultPageTitle is the document title prefix (v11 "AI 中心 - {site}").
	defaultPageTitle = "AI 中心"
	// defaultCaseTitle is the v11 case title fallback (案例).
	defaultCaseTitle = "案例"
)

// Tool is one entry in the AI tool directory (v11 Ai::demoTools row). Only the
// fields consumed by the index template (id and name) are modelled here; the
// description/online/price fields belong to the create/cases slices.
type Tool struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// Case is one showcase case (v11 ai_cases media row: id/title/prompt/tool_name/
// original/result/thumb/create_href). Image URLs and create_href are expected to
// be pre-resolved by the internal page API (this slice does not reach business
// storage or the url_rule/img_url engine).
type Case struct {
	ID         string `json:"id,omitempty"`
	Title      string `json:"title,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	Original   string `json:"original,omitempty"`
	Result     string `json:"result,omitempty"`
	Thumb      string `json:"thumb,omitempty"`
	CreateHref string `json:"create_href,omitempty"`
}

// ResolvedTitle returns the case title (v11 case.title|default('案例')).
func (c Case) ResolvedTitle() string {
	if c.Title != "" {
		return c.Title
	}
	return defaultCaseTitle
}

// OriginalImage returns the reference image URL (v11 case.original, trimmed).
func (c Case) OriginalImage() string {
	return strings.TrimSpace(c.Original)
}

// ResultImage returns the generated image URL (v11 case.result|default
// (case.thumb), trimmed).
func (c Case) ResultImage() string {
	if r := strings.TrimSpace(c.Result); r != "" {
		return r
	}
	return strings.TrimSpace(c.Thumb)
}

// Href returns the case create href (v11 case.create_href|default(_create_href)).
func (c Case) Href(fallback string) string {
	if c.CreateHref != "" {
		return c.CreateHref
	}
	return fallback
}

// Page is the typed model for the lulu AI 中心 first screen. Every field that
// reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11 _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>；为空时由 DocumentTitle 推导为
	// "AI 中心 - {site}"（v11 index.twig title 块）。
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta index_des).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, `/ai`).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// ToolID is the resolved tool id (v11 tool_id, default 43).
	ToolID string `json:"tool_id,omitempty"`
	// ToolName is the resolved tool display name (v11 tool.name).
	ToolName string `json:"tool_name,omitempty"`
	// ToolOnline is the v11 tool_online switch. A nil pointer means "not set"
	// and, matching the Twig `tool_online|default(true)`, defaults to online.
	// Use OnlineOn/OnlineOff to set an explicit value, or IsOnline to read the
	// resolved value.
	ToolOnline *bool `json:"tool_online,omitempty"`
	// View is the v11 view param (tools/cases), default tools.
	View string `json:"view,omitempty"`

	// Tools are the tool directory entries for the tool menu (v11 tools).
	Tools []Tool `json:"tools,omitempty"`
	// Cases are the showcase cases (v11 cases, ai_cases media rows). An empty
	// slice renders the empty state.
	Cases []Case `json:"cases,omitempty"`

	// Error, when non-empty, switches the page to the controlled failure state
	// (role=alert) and suppresses all normal content.
	Error string `json:"error,omitempty"`
}

// IsOnline reports whether the tool renders the online workspace. A nil
// ToolOnline means "not configured" and defaults to online, matching the v11
// tool_online default of true.
func (p Page) IsOnline() bool { return p.ToolOnline == nil || *p.ToolOnline }

// IsOffline reports whether the offline (不存在/已下线) state must render.
func (p Page) IsOffline() bool { return !p.IsOnline() }

// HasError reports whether the page renders the controlled failure state.
func (p Page) HasError() bool { return p.Error != "" }

// OnlineOn returns a non-nil pointer to true (tool online).
func OnlineOn() *bool { b := true; return &b }

// OnlineOff returns a non-nil pointer to false (tool offline).
func OnlineOff() *bool { b := false; return &b }

// DocumentTitle returns the document <title> (v11 "AI 中心 - {site}"): explicit
// Title, then "AI 中心 - {SiteName}", then "AI 中心".
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultPageTitle + " - " + p.SiteName
	}
	return defaultPageTitle
}

// ResolvedToolID returns the tool id, falling back to the demo tool id (43).
func (p Page) ResolvedToolID() string {
	if p.ToolID != "" {
		return p.ToolID
	}
	return defaultToolID
}

// ResolvedToolName returns the tool display name, falling back to AI 生图.
func (p Page) ResolvedToolName() string {
	if p.ToolName != "" {
		return p.ToolName
	}
	return defaultToolName
}

// ResolvedView returns the view param, falling back to tools.
func (p Page) ResolvedView() string {
	if p.View != "" {
		return p.View
	}
	return defaultView
}

// CreateHref returns the create link (v11 /ai/create/{tool_id}).
func (p Page) CreateHref() string {
	return "/ai/create/" + p.ResolvedToolID()
}

// CasesHref returns the all-cases link (v11 /ai/cases/{tool_id}).
func (p Page) CasesHref() string {
	return "/ai/cases/" + p.ResolvedToolID()
}

// HasToolMenu reports whether the tool dropdown is rendered (v11 only when
// tools|length > 1).
func (p Page) HasToolMenu() bool { return len(p.Tools) > 1 }

// CaseNo returns the 1-based case number (v11 loop.index).
func (Page) CaseNo(i int) int { return i + 1 }

// CaseID resolves a case id, falling back to the 1-based index (v11
// case.id|default(loop.index)).
func (Page) CaseID(c Case, idx int) string {
	if c.ID != "" {
		return c.ID
	}
	return strconv.Itoa(idx + 1)
}

// FirstPrompt returns the first case's prompt, used to prefill the 同款创作
// link (v11 data-lulu-ai-prompt on the first case). Empty when there are no
// cases or the first case has no prompt.
func (p Page) FirstPrompt() string {
	if len(p.Cases) == 0 {
		return ""
	}
	return p.Cases[0].Prompt
}

// Render executes the lulu AI 中心 template into w. The language default is
// applied to a local copy so the embedded template can read it directly without
// mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return indexTmpl.Execute(w, p)
}
