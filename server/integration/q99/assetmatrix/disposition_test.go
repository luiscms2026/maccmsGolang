package assetmatrix

import (
	"strings"
	"testing"
)

// syntheticInventory is a small all-disposed inventory used to exercise the
// checker mechanics independently of the real baseline.
func syntheticInventory() Inventory {
	return Inventory{
		Pages: []Page{
			{Theme: "default", Method: "GET", Route: "/vod", Action: "Vod/index"},       // implemented
			{Theme: "default", Method: "GET", Route: "/art", Action: "Art/index"},       // uncovered
			{Theme: "default", Method: "GET", Route: "/rss", Action: "Rss/index"},       // excluded (endpoint)
			{Theme: "default", Method: "GET", Route: "/:lang/vod", Action: "Vod/index"}, // uncovered (lang variant)
		},
		Templates: []Template{
			{Theme: "default", Path: "html/vod/index.twig"},     // implemented
			{Theme: "default", Path: "html/art/index.twig"},     // uncovered
			{Theme: "default", Path: "html/widget/header.twig"}, // excluded (shared partial)
		},
		Components: []Component{
			{Path: "page-builder-kit/components/carousel/vod_carousel/template.twig"}, // uncovered
		},
	}
}

func syntheticState() ServerState {
	return ServerState{
		RenderEntries: map[string]map[string]bool{
			"default": {"vod_index": true},
		},
		HTMLPages: map[string]map[string]bool{
			"default": {"vod_index": true},
		},
	}
}

// TestSyntheticAllDisposedPasses is the positive case (正例：合成主题清单全处置通过):
// a synthetic inventory where every item carries a disposition builds a complete
// report and Validate returns nil.
func TestSyntheticAllDisposedPasses(t *testing.T) {
	inv := syntheticInventory()
	rep := BuildReport(inv, syntheticState())

	if err := Validate(inv, rep); err != nil {
		t.Fatalf("Validate() = %v, want nil (every item disposed)", err)
	}

	pages := countDispositions(rep.Pages)
	wantPages := map[Disposition]int{DispositionImplemented: 1, DispositionExcluded: 1, DispositionUncovered: 2}
	if !dispositionsEqual(pages, wantPages) {
		t.Fatalf("page dispositions = %v, want %v", pages, wantPages)
	}
	tmpls := countDispositions(rep.Templates)
	wantTmpls := map[Disposition]int{DispositionImplemented: 1, DispositionExcluded: 1, DispositionUncovered: 1}
	if !dispositionsEqual(tmpls, wantTmpls) {
		t.Fatalf("template dispositions = %v, want %v", tmpls, wantTmpls)
	}
	comps := countDispositions(rep.Components)
	if comps[DispositionUncovered] != 1 {
		t.Fatalf("component dispositions = %v, want 1 uncovered", comps)
	}
}

// TestComponentsAreUncoveredNotExcluded locks the P1 fix: the in-scope
// page-builder-kit components are Uncovered (Go-native builder not yet built),
// never Excluded (there is no documented out-of-scope negative example), never
// Implemented. 组件不等于整站.
func TestComponentsAreUncoveredNotExcluded(t *testing.T) {
	components := []Component{
		{Path: "page-builder-kit/components/carousel/vod_carousel/template.twig"},
		{Path: "page-builder-kit/presets/preset-clean/template.twig"},
	}
	results := ClassifyComponents(components)
	for _, c := range components {
		r, ok := results[componentKey(c)]
		if !ok {
			t.Fatalf("component %q missing from report (silent drop)", c.Path)
		}
		if r.Disposition != DispositionUncovered {
			t.Fatalf("component %q disposition = %q, want uncovered (not excluded)", c.Path, r.Disposition)
		}
		if r.Reason == "" {
			t.Fatalf("component %q uncovered without reason", c.Path)
		}
	}
}

// TestOnlyVodUserMapTemplatesRestUncovered is the negative case (反例：仅有
// vod/user/map 等模板时其余页面被标 uncovered 而非静默通过): with only
// vod/user/map render entries present, every other page-type is classified
// Uncovered and stays in the report — never silently passed as implemented.
func TestOnlyVodUserMapTemplatesRestUncovered(t *testing.T) {
	st := ServerState{
		RenderEntries: map[string]map[string]bool{
			"default": {"vod_index": true, "user": true, "map": true},
		},
		HTMLPages: map[string]map[string]bool{
			"default": {"vod_index": true, "user": true, "map": true},
		},
	}
	inv := Inventory{Pages: []Page{
		{Theme: "default", Method: "GET", Route: "/vod", Action: "Vod/index"},
		{Theme: "default", Method: "GET", Route: "/art", Action: "Art/index"},
		{Theme: "default", Method: "GET", Route: "/actor", Action: "Actor/index"},
		{Theme: "default", Method: "GET", Route: "/topic", Action: "Topic/index"},
		{Theme: "default", Method: "GET", Route: "/short-drama", Action: "ShortDrama/index"},
	}}
	rep := BuildReport(inv, st)

	if got := rep.Pages[pageKey(inv.Pages[0])].Disposition; got != DispositionImplemented {
		t.Fatalf("vod page disposition = %q, want implemented", got)
	}
	for _, p := range inv.Pages[1:] {
		r, ok := rep.Pages[pageKey(p)]
		if !ok {
			t.Fatalf("page %q missing from report (silent drop)", p.Action)
		}
		if r.Disposition == DispositionImplemented {
			t.Fatalf("page %q classified implemented despite no render entry (silent pass)", p.Action)
		}
		if r.Disposition != DispositionUncovered {
			t.Fatalf("page %q disposition = %q, want uncovered", p.Action, r.Disposition)
		}
		if r.Reason == "" {
			t.Fatalf("uncovered page %q must carry a reason", p.Action)
		}
	}
	if err := Validate(inv, rep); err != nil {
		t.Fatalf("Validate() = %v, want nil (uncovered is a valid, honest disposition)", err)
	}
}

// TestLangVariantNotSilentlyRendered enforces 缺译/禁用语言不得静默标已渲染: a
// :lang-prefixed route is Uncovered even when its base page-type has a render
// entry, because the SSR renders zh-Hans only.
func TestLangVariantNotSilentlyRendered(t *testing.T) {
	st := ServerState{
		RenderEntries: map[string]map[string]bool{
			"default": {"vod_index": true, "map": true},
		},
		HTMLPages: map[string]map[string]bool{
			"default": {"vod_index": true, "map": true},
		},
	}
	inv := Inventory{Pages: []Page{
		{Theme: "default", Method: "GET", Route: "/:lang/vod", Action: "Vod/index"},
		{Theme: "default", Method: "GET", Route: "/:lang/map", Action: "Map/index"},
	}}
	rep := BuildReport(inv, st)

	for _, p := range inv.Pages {
		r := rep.Pages[pageKey(p)]
		if r.Disposition == DispositionImplemented {
			t.Fatalf("lang-variant route %q classified implemented (silent render)", p.Route)
		}
		if r.Disposition != DispositionUncovered {
			t.Fatalf("lang-variant route %q = %q, want uncovered", p.Route, r.Disposition)
		}
		if !strings.Contains(r.Reason, "zh-Hans") {
			t.Fatalf("lang-variant reason = %q, want it to record the zh-Hans-only SSR", r.Reason)
		}
	}
}

// TestHTMLWithoutEntryIsUncovered enforces that an .html template without a Go
// render entry is Uncovered (待联调), never Implemented — an .html file alone is
// not a render entry.
func TestHTMLWithoutEntryIsUncovered(t *testing.T) {
	st := ServerState{
		RenderEntries: map[string]map[string]bool{
			"default": {},
		},
		HTMLPages: map[string]map[string]bool{
			"default": {"home": true},
		},
	}
	inv := Inventory{Pages: []Page{
		{Theme: "default", Method: "GET", Route: "/", Action: "Index/index"},
	}}
	rep := BuildReport(inv, st)

	r := rep.Pages[pageKey(inv.Pages[0])]
	if r.Disposition == DispositionImplemented {
		t.Fatal("home with .html but no render entry classified implemented")
	}
	if r.Disposition != DispositionUncovered {
		t.Fatalf("disposition = %q, want uncovered", r.Disposition)
	}
	if !strings.Contains(r.Reason, "待联调") {
		t.Fatalf("reason = %q, want it to record the pending wiring (待联调)", r.Reason)
	}
}

// TestSilentDropDetected is the enforcement of 而非静默: a report that omits an
// inventory item fails Validate, naming the missing item.
func TestSilentDropDetected(t *testing.T) {
	inv := Inventory{
		Pages: []Page{
			{Theme: "default", Method: "GET", Route: "/vod", Action: "Vod/index"},
			{Theme: "default", Method: "GET", Route: "/art", Action: "Art/index"},
		},
	}
	// A buggy report that only carries the implemented page and drops "/art".
	rep := Report{
		Pages: map[string]Result{
			pageKey(inv.Pages[0]): {Disposition: DispositionImplemented},
		},
		Templates:  map[string]Result{},
		Components: map[string]Result{},
	}
	err := Validate(inv, rep)
	if err == nil {
		t.Fatal("Validate() = nil, want error for the silently-dropped page \"/art\"")
	}
	if !strings.Contains(err.Error(), "Art/index") {
		t.Fatalf("Validate() error = %q, want it to name the dropped item", err)
	}
}

// TestEmptyDispositionFails enforces that an empty disposition is a silent drop.
func TestEmptyDispositionFails(t *testing.T) {
	inv := Inventory{Pages: []Page{
		{Theme: "default", Method: "GET", Route: "/art", Action: "Art/index"},
	}}
	rep := Report{
		Pages:      map[string]Result{pageKey(inv.Pages[0]): {Disposition: ""}},
		Templates:  map[string]Result{},
		Components: map[string]Result{},
	}
	if err := Validate(inv, rep); err == nil {
		t.Fatal("Validate() = nil, want error for empty disposition")
	}
}

// TestExcludedWithoutReasonFails enforces that Excluded items carry a negative
// example.
func TestExcludedWithoutReasonFails(t *testing.T) {
	inv := Inventory{Templates: []Template{
		{Theme: "default", Path: "html/widget/header.twig"},
	}}
	rep := Report{
		Pages:      map[string]Result{},
		Templates:  map[string]Result{templateKey(inv.Templates[0]): {Disposition: DispositionExcluded}},
		Components: map[string]Result{},
	}
	if err := Validate(inv, rep); err == nil {
		t.Fatal("Validate() = nil, want error for excluded item without a negative example")
	}
}

// TestUncoveredWithoutReasonFails enforces that Uncovered items also carry an
// honest annotation (P2 #4: the uncovered-empty-reason path is covered on its
// own, not only as a shared branch with Excluded).
func TestUncoveredWithoutReasonFails(t *testing.T) {
	inv := Inventory{Components: []Component{
		{Path: "page-builder-kit/components/carousel/vod_carousel/template.twig"},
	}}
	rep := Report{
		Pages:      map[string]Result{},
		Templates:  map[string]Result{},
		Components: map[string]Result{componentKey(inv.Components[0]): {Disposition: DispositionUncovered}},
	}
	if err := Validate(inv, rep); err == nil {
		t.Fatal("Validate() = nil, want error for uncovered item without a reason")
	}
}

// TestPageTypeMapping pins the action -> page-type mapping for the SSR-covered
// page types and a few uncovered ones, so a mapping change cannot drift silently.
func TestPageTypeMapping(t *testing.T) {
	cases := []struct {
		action   string
		wantType string
		wantKind pageKind
	}{
		{"Index/index", "home", kindRenderPage},
		{"Vod/index", "vod_index", kindRenderPage},
		{"Vod/show", "vod_detail", kindRenderPage},
		{"ModuleShow/vod", "vod_show", kindRenderPage},
		{"Type/show", "type_index", kindRenderPage},
		{"Search/show", "vod_search", kindRenderPage},
		{"Map/index", "map", kindRenderPage},
		{"Live/show", "live_detail", kindRenderPage},
		{"AiChat/show", "ai_chat", kindRenderPage},
		{"AiChat/thread", "ai_chat_thread", kindRenderPage},
		{"Art/index", "art", kindRenderPage},
		{"Actor/show", "actor", kindRenderPage},
		{"ShortDrama/show", "short_drama", kindRenderPage},
		{"Playlist/show", "playlists", kindRenderPage},
		{"Player/js", "player_js", kindEndpoint},
		{"Rss/index", "rss", kindEndpoint},
		{"Ad/click", "ad", kindEndpoint},
		{"Pwa/manifest", "pwa", kindEndpoint},
	}
	for _, c := range cases {
		gotType, gotKind := pageTypeOf(c.action)
		if gotType != c.wantType || gotKind != c.wantKind {
			t.Errorf("pageTypeOf(%q) = (%q, %v), want (%q, %v)", c.action, gotType, gotKind, c.wantType, c.wantKind)
		}
	}
}

// TestTemplatePageTypeMapping pins the template-path -> page-type mapping.
func TestTemplatePageTypeMapping(t *testing.T) {
	cases := []struct {
		path     string
		wantType string
		wantKind templateKind
	}{
		{"html/index/index.twig", "home", kindPage},
		{"html/vod/index.twig", "vod_index", kindPage},
		{"html/vod/show.twig", "vod_show", kindPage},
		{"html/vod/detail.twig", "vod_detail", kindPage},
		{"html/vod/detail_pwd.twig", "vod_detail_pwd", kindPage},
		{"html/vod/search.twig", "vod_search", kindPage},
		{"html/vod/play.twig", "play", kindPage},
		{"html/type/index.twig", "type_index", kindPage},
		{"html/map/index.twig", "map", kindPage},
		{"html/art/index.twig", "art", kindPage},
		{"html/short_drama/index.twig", "short_drama", kindPage},
		{"html/label/recommended.twig", "recommended", kindPage},
		{"html/vod/rss.twig", "rss", kindFeed},
		{"html/widget/header.twig", "widget", kindSharedPartial},
		{"html/layout/base.twig", "layout", kindSharedPartial},
		{"html/user/_auth_head.twig", "user", kindSharedPartial},
		{"close.twig", "close", kindSharedPartial},
	}
	for _, c := range cases {
		gotType, gotKind := templatePageTypeOf(c.path)
		if gotType != c.wantType || gotKind != c.wantKind {
			t.Errorf("templatePageTypeOf(%q) = (%q, %v), want (%q, %v)", c.path, gotType, gotKind, c.wantType, c.wantKind)
		}
	}
}

// TestAiChatThreadAndDetailPwdAreUncovered locks the two wave10 P1 fixes: the
// per-thread AI chat page (AiChat/thread, GET /ai-chat/:id) and the vod
// password-gate template (html/vod/detail_pwd.twig) must be classified
// Uncovered, never silently folded into the implemented ai_chat/vod_detail
// entries (缺译/禁用语言/禁用入口不得静默标为已渲染).
func TestAiChatThreadAndDetailPwdAreUncovered(t *testing.T) {
	// ai_chat and vod_detail have real render entries; thread/detail_pwd do not.
	st := ServerState{
		RenderEntries: map[string]map[string]bool{
			"default": {"ai_chat": true, "vod_detail": true},
		},
		HTMLPages: map[string]map[string]bool{
			"default": {"ai_chat": true, "vod_detail": true},
		},
	}
	inv := Inventory{
		Pages: []Page{
			{Theme: "default", Method: "GET", Route: "/ai-chat", Action: "AiChat/show"},
			{Theme: "default", Method: "GET", Route: "/ai-chat/:id", Action: "AiChat/thread"},
		},
		Templates: []Template{
			{Theme: "default", Path: "html/vod/detail.twig"},
			{Theme: "default", Path: "html/vod/detail_pwd.twig"},
		},
	}
	rep := BuildReport(inv, st)

	if got := rep.Pages[pageKey(inv.Pages[0])].Disposition; got != DispositionImplemented {
		t.Fatalf("AiChat/show disposition = %q, want implemented", got)
	}
	thread := rep.Pages[pageKey(inv.Pages[1])]
	if thread.Disposition == DispositionImplemented {
		t.Fatal("AiChat/thread classified implemented despite no thread render entry")
	}
	if thread.Disposition != DispositionUncovered {
		t.Fatalf("AiChat/thread disposition = %q, want uncovered", thread.Disposition)
	}
	if thread.Reason == "" {
		t.Fatal("AiChat/thread uncovered without reason")
	}

	if got := rep.Templates[templateKey(inv.Templates[0])].Disposition; got != DispositionImplemented {
		t.Fatalf("vod/detail.twig disposition = %q, want implemented", got)
	}
	pwd := rep.Templates[templateKey(inv.Templates[1])]
	if pwd.Disposition == DispositionImplemented {
		t.Fatal("vod/detail_pwd.twig classified implemented despite no password-gate render entry")
	}
	if pwd.Disposition != DispositionUncovered {
		t.Fatalf("vod/detail_pwd.twig disposition = %q, want uncovered", pwd.Disposition)
	}
	if pwd.Reason == "" {
		t.Fatal("vod/detail_pwd.twig uncovered without reason")
	}

	if err := Validate(inv, rep); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func dispositionsEqual(a, b map[Disposition]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range b {
		if a[k] != v {
			return false
		}
	}
	return true
}
