// Package assetmatrix implements the Q99 页面/模板/组件处置核对器 (page /
// template / component disposition checker). It cross-references the v11 theme
// inventory — 559 page-matrix candidates (docs/reference/raw/page-matrix.tsv),
// 455 templates (docs/reference/raw/templates.tsv) and 346 page-builder-kit
// twig files (theme-parity.md 口径) — against the actual SSR render entries and
// html template coverage under ssr/internal/render/templates for the three
// themes default/kanju/lulu, and asserts that every item carries exactly one
// disposition:
//
//   - implemented (实现): a theme page-type with a real Go html/template render
//     entry (a non-test .go file that declares a Render* function and embeds the
//     page template via //go:embed);
//   - excluded (排除+负例): deliberately out of scope, each carrying a documented
//     negative example (non-HTML endpoints such as rss/ad/pwa/healthz/td-pkg-
//     asset/player-js, shared partials folded into page templates);
//   - uncovered (未覆盖如实标注): neither implemented nor excluded — reported
//     explicitly with a reason, never silently dropped. This includes the in-
//     scope-but-not-yet-built PageBuilder components (D06), the :lang-prefixed
//     multi-language variants (缺译/禁用语言) and page-types whose .html exists
//     but is not wired to a render entry (待联调).
//
// The "no silent drop" guarantee is Validate: it fails when any inventory item
// is missing from the report, has an empty disposition, or an excluded/
// uncovered item lacks its reason. A page whose theme has an .html file but no
// render entry is Uncovered (待联调), never Implemented — an .html file alone is
// not a render entry.
//
// This package reuses the cmdtable package's three-way Disposition type and
// Result semantics (复用 cmdtable 的三态 Disposition 语义与「无静默丢弃」保证),
// so the two Q99 checkers cannot drift apart on disposition vocabulary.
//
// This package is a component, not the whole-site Q99 acceptance (组件不等于整站):
// it owns only the disposition mechanics and the baseline evidence. Route/menu/
// HTTP wiring, the internal page API dispatch, the builder implementation and
// cross-node behaviour stay with the integrator.
package assetmatrix

import (
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/q99/cmdtable"
)

// Disposition is the three-way outcome for one inventory item, aliased to the
// cmdtable package's type so the two checkers share one vocabulary.
type Disposition = cmdtable.Disposition

// Result is one item's disposition plus the supporting reason, aliased to the
// cmdtable package's type. Reason is mandatory for Excluded (the negative
// example) and Uncovered (why it is not yet covered); Implemented leaves it
// empty.
type Result = cmdtable.Result

// The three disposition constants, aliased to the cmdtable package's constants.
const (
	// DispositionImplemented marks an item with a real SSR render entry.
	DispositionImplemented = cmdtable.DispositionImplemented
	// DispositionExcluded marks an item deliberately out of scope; its Result
	// must carry the negative example as Reason.
	DispositionExcluded = cmdtable.DispositionExcluded
	// DispositionUncovered marks an item neither implemented nor excluded; its
	// Result must carry the honest annotation as Reason (未覆盖如实标注).
	DispositionUncovered = cmdtable.DispositionUncovered
)

// Page is one page-matrix.tsv candidate row. Theme is one of default/kanju/lulu;
// Method is GET/POST/ANY; Route is the v11 route path; Action is the v11
// Controller/action identifier (e.g. "Vod/show").
type Page struct {
	Theme  string
	Method string
	Route  string
	Action string
}

// Template is one templates.tsv candidate row. Path is relative to the theme
// package root, e.g. "html/vod/index.twig" or the root fragment "close.twig".
type Template struct {
	Theme string
	Path  string
}

// Component is one page-builder-kit twig file (theme-parity.md 口径, 346 files).
type Component struct {
	Path string // e.g. "page-builder-kit/components/carousel/vod_carousel/template.twig"
}

// Inventory is the complete item universe the checker must dispose. Nothing in
// it may be left without a disposition.
type Inventory struct {
	Pages      []Page
	Templates  []Template
	Components []Component
}

// ServerState is the actual SSR coverage, extracted from the real code
// (state.go) rather than hand-asserted, so the disposition cannot be faked.
type ServerState struct {
	// RenderEntries maps theme -> page-type -> true when a real Go render entry
	// exists under ssr/internal/render/templates/{theme}/{page}/ (a non-test .go
	// file declaring a Render* function and a //go:embed directive).
	RenderEntries map[string]map[string]bool
	// HTMLPages maps theme -> page-type -> true when at least one .html template
	// exists under that theme/page.
	HTMLPages map[string]map[string]bool
}

// hasRenderEntry reports whether the theme has a real render entry for pageType.
func (s ServerState) hasRenderEntry(theme, pageType string) bool {
	return s.RenderEntries[theme][pageType]
}

// hasHTML reports whether the theme has an .html template for pageType.
func (s ServerState) hasHTML(theme, pageType string) bool {
	return s.HTMLPages[theme][pageType]
}

// Report is the disposition outcome for a whole inventory.
type Report struct {
	Pages      map[string]Result
	Templates  map[string]Result
	Components map[string]Result
}

// pageKey returns the stable report key for a page candidate.
func pageKey(p Page) string {
	return p.Theme + "\x00" + p.Method + "\x00" + p.Route + "\x00" + p.Action
}

// templateKey returns the stable report key for a template candidate.
func templateKey(t Template) string { return t.Theme + "\x00" + t.Path }

// componentKey returns the stable report key for a component candidate.
func componentKey(c Component) string { return c.Path }

// ClassifyPages assigns each page its disposition against the real SSR coverage.
func ClassifyPages(pages []Page, st ServerState) map[string]Result {
	out := make(map[string]Result, len(pages))
	for _, p := range pages {
		out[pageKey(p)] = classifyPage(p, st)
	}
	return out
}

func classifyPage(p Page, st ServerState) Result {
	// 缺译/禁用语言：a :lang-prefixed route is a multi-language variant. The SSR
	// renders zh-Hans only and has no language dispatch, so the variant must not
	// be silently marked rendered.
	if isLangVariant(p.Route) {
		return Result{Disposition: DispositionUncovered, Reason: langVariantReason}
	}
	pageType, kind := pageTypeOf(p.Action)
	if kind == kindEndpoint {
		return Result{Disposition: DispositionExcluded, Reason: endpointReason(pageType)}
	}
	if st.hasRenderEntry(p.Theme, pageType) {
		return Result{Disposition: DispositionImplemented}
	}
	if st.hasHTML(p.Theme, pageType) {
		return Result{Disposition: DispositionUncovered, Reason: htmlWithoutEntryReason}
	}
	return Result{Disposition: DispositionUncovered, Reason: fmt.Sprintf("页型 %q 在主题 %q 无 Go html/template 渲染入口（未覆盖）", pageType, p.Theme)}
}

// ClassifyTemplates assigns each template its disposition against the real SSR
// coverage.
func ClassifyTemplates(templates []Template, st ServerState) map[string]Result {
	out := make(map[string]Result, len(templates))
	for _, t := range templates {
		out[templateKey(t)] = classifyTemplate(t, st)
	}
	return out
}

func classifyTemplate(t Template, st ServerState) Result {
	pageType, kind := templatePageTypeOf(t.Path)
	switch kind {
	case kindSharedPartial:
		return Result{Disposition: DispositionExcluded, Reason: sharedPartialReason}
	case kindFeed:
		return Result{Disposition: DispositionExcluded, Reason: feedTemplateReason}
	}
	if st.hasRenderEntry(t.Theme, pageType) {
		return Result{Disposition: DispositionImplemented}
	}
	if st.hasHTML(t.Theme, pageType) {
		return Result{Disposition: DispositionUncovered, Reason: htmlWithoutEntryReason}
	}
	return Result{Disposition: DispositionUncovered, Reason: fmt.Sprintf("模板 %q 无 Go html/template 等价页（未覆盖）", t.Path)}
}

// ClassifyComponents assigns each page-builder-kit component its disposition.
//
// The PageBuilder component system is in scope — confirmed.md B04 adopts
// 「受限 Go 模板、组件 JSON 和样式」 and issues.md D06 requires mapping the 108
// component directories, presets and shared fragments and building the
// designer. At this baseline the Go-native component/builder implementation has
// not landed (no server/service/builder pagebuilder package), so every
// component is honestly Uncovered (未覆盖), never Excluded — there is no
// documented out-of-scope negative example that applies — and never Implemented.
// 组件不等于整站: this checker owns the disposition only; the builder
// implementation stays with the D06 integrator.
func ClassifyComponents(components []Component) map[string]Result {
	out := make(map[string]Result, len(components))
	for _, c := range components {
		out[componentKey(c)] = Result{Disposition: DispositionUncovered, Reason: componentUncoveredReason}
	}
	return out
}

// BuildReport classifies a full inventory against the real SSR state.
func BuildReport(inv Inventory, st ServerState) Report {
	return Report{
		Pages:      ClassifyPages(inv.Pages, st),
		Templates:  ClassifyTemplates(inv.Templates, st),
		Components: ClassifyComponents(inv.Components),
	}
}

// Validate asserts the "every item has a disposition" guarantee (断言每项有处置):
// every inventory item must appear in the report with one of the three valid
// dispositions; excluded items must carry a negative example (Reason); uncovered
// items must be honestly annotated (Reason). It returns an error naming the
// first silent or mis-disposed item — the exact opposite of a silent drop
// (被标未覆盖而非静默). Extra report entries that are not in the inventory are
// not a silent drop and are left to the caller's discretion. The semantics
// mirror cmdtable.Validate.
func Validate(inv Inventory, rep Report) error {
	for _, p := range inv.Pages {
		if err := validateOne(pageKey(p), "page", rep.Pages[pageKey(p)]); err != nil {
			return err
		}
	}
	for _, t := range inv.Templates {
		if err := validateOne(templateKey(t), "template", rep.Templates[templateKey(t)]); err != nil {
			return err
		}
	}
	for _, c := range inv.Components {
		if err := validateOne(componentKey(c), "component", rep.Components[componentKey(c)]); err != nil {
			return err
		}
	}
	return nil
}

func validateOne(name, kind string, r Result) error {
	switch r.Disposition {
	case DispositionImplemented, DispositionExcluded, DispositionUncovered:
	default:
		return fmt.Errorf("%s %q: no disposition (silent drop)", kind, name)
	}
	if r.Disposition == DispositionImplemented {
		return nil
	}
	if r.Reason == "" {
		return fmt.Errorf("%s %q: %s without reason/negative example (silent)", kind, name, r.Disposition)
	}
	return nil
}

// countDispositions returns the per-disposition tally for a result map.
func countDispositions(results map[string]Result) map[Disposition]int {
	out := make(map[Disposition]int, 3)
	for _, r := range results {
		out[r.Disposition]++
	}
	return out
}
