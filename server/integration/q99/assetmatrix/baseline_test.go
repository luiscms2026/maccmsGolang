package assetmatrix

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// themeRenderEntries are the page-types with a real Go render entry (non-test
// .go file declaring a Render* function + //go:embed) at this baseline, per
// theme. They are asserted by name so the "render entry ≠ .html file"
// distinction cannot drift silently.
var themeRenderEntries = map[string][]string{
	"default": {"ai_chat", "live_detail", "map", "type_index", "user", "vod_detail", "vod_index", "vod_search", "vod_show"},
	"kanju":   {"map", "type_index", "user", "vod_detail", "vod_index", "vod_search", "vod_show"},
	"lulu":    {"home", "map", "type_index", "user", "vod_detail", "vod_index", "vod_search", "vod_show"},
}

// htmlWithoutEntryThemes are the theme/page-type pairs that have an .html
// template but no render entry at this baseline (待联调): the default and kanju
// homepages have home.html + a contract test but no home.go render entry. lulu
// has home.go, so its homepage is a real render entry.
var htmlWithoutEntryThemes = map[string][]string{
	"default": {"home"},
	"kanju":   {"home"},
}

// uncoveredPageTypes are page types that exist in the v11 inventory but have no
// SSR render entry in ANY theme at this baseline. They must be classified
// Uncovered (never Implemented, never silently Excluded).
var uncoveredPageTypes = []string{
	"art", "manga", "actor", "role", "topic", "website", "plot", "gbook",
	"comment", "label", "play", "down", "short_drama", "playlists",
	"ai", "ai_search", "calendar", "midnight", "download", "series",
	"recommended", "verify", "live_index", "search_hub", "vod_last",
	"vod_copyright", "vod_role", "publish_gate", "lang_switch", "user_sub",
	"ai_chat_thread", "vod_detail_pwd",
}

// TestQ99 is the Q99 domain entry for the page/template/component disposition
// checker. It runs the real baseline: extracts the actual SSR render entries and
// html coverage, classifies the full 559/455/346 inventory, asserts the counts
// and the key distinctions (implemented vs uncovered vs excluded vs language
// variant vs in-scope-but-unbuilt component), and proves no item is silently
// dropped. It is a component-level check, not the whole-site Q99 acceptance
// (组件不等于整站).
func TestQ99(t *testing.T) {
	t.Run("InventoryCounts", func(t *testing.T) {
		inv := DefaultInventory()
		if got := len(inv.Pages); got != 559 {
			t.Fatalf("pages = %d, want 559", got)
		}
		if got := len(inv.Templates); got != 455 {
			t.Fatalf("templates = %d, want 455", got)
		}
		if got := len(inv.Components); got != 346 {
			t.Fatalf("components = %d, want 346", got)
		}
		if d := duplicatePageKeys(inv.Pages); d != "" {
			t.Fatalf("duplicate page key %q", d)
		}
		if d := duplicateTemplateKeys(inv.Templates); d != "" {
			t.Fatalf("duplicate template key %q", d)
		}
		if d := duplicateComponentKeys(inv.Components); d != "" {
			t.Fatalf("duplicate component key %q", d)
		}
	})

	t.Run("EveryActionMapped", func(t *testing.T) {
		// No page-matrix action may fall through to the unknown-action default
		// (which returns the raw action as page-type): that would be a silent,
		// un-mapped bucket. Every one of the 123 actions must be explicitly
		// mapped to a canonical page-type or a non-HTML endpoint.
		inv := DefaultInventory()
		for _, p := range inv.Pages {
			pt, kind := pageTypeOf(p.Action)
			if kind == kindRenderPage && pt == p.Action {
				t.Fatalf("action %q not explicitly mapped (fell through to default)", p.Action)
			}
		}
	})

	t.Run("ServerState", func(t *testing.T) {
		st, err := ExtractServerState()
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		for _, theme := range themes {
			got := sortedKeys(st.RenderEntries[theme])
			want := append([]string(nil), themeRenderEntries[theme]...)
			sort.Strings(want)
			if !stringSliceEqual(got, want) {
				t.Fatalf("theme %q render entries = %v, want %v", theme, got, want)
			}
			// The html-without-entry pairs must be present in HTMLPages but
			// absent from RenderEntries.
			for _, pt := range htmlWithoutEntryThemes[theme] {
				if !st.HTMLPages[theme][pt] {
					t.Fatalf("theme %q page %q: want .html present", theme, pt)
				}
				if st.RenderEntries[theme][pt] {
					t.Fatalf("theme %q page %q: unexpected render entry (待联调)", theme, pt)
				}
			}
		}
	})

	t.Run("PageDispositions", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState()
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st)

		got := countDispositions(rep.Pages)
		want := map[Disposition]int{
			DispositionImplemented: 33,
			DispositionExcluded:    54,
			DispositionUncovered:   472,
		}
		if !dispositionsEqual(got, want) {
			t.Fatalf("page dispositions = %v, want %v", got, want)
		}

		// Spot-check the known distinctions.
		assertPageDisposition(t, rep.Pages, Page{Theme: "default", Method: "GET", Route: "/vod", Action: "Vod/index"}, DispositionImplemented)
		assertPageDisposition(t, rep.Pages, Page{Theme: "lulu", Method: "GET", Route: "/type/:en", Action: "Type/show"}, DispositionImplemented)
		assertPageDisposition(t, rep.Pages, Page{Theme: "lulu", Method: "GET", Route: "/search", Action: "Search/show"}, DispositionImplemented)
		assertPageDisposition(t, rep.Pages, Page{Theme: "default", Method: "GET", Route: "/art", Action: "Art/index"}, DispositionUncovered)
		assertPageDisposition(t, rep.Pages, Page{Theme: "default", Method: "GET", Route: "/rss", Action: "Rss/index"}, DispositionExcluded)
		assertPageDisposition(t, rep.Pages, Page{Theme: "default", Method: "GET", Route: "/player/:file", Action: "Player/js"}, DispositionExcluded)
		assertPageDisposition(t, rep.Pages, Page{Theme: "lulu", Method: "GET", Route: "/", Action: "Index/index"}, DispositionImplemented)
		assertPageDisposition(t, rep.Pages, Page{Theme: "default", Method: "GET", Route: "/", Action: "Index/index"}, DispositionUncovered)
		// P1 regression locks: AiChat/thread is a distinct, unimplemented
		// page (the SSR renders only AiChat/show), never folded into ai_chat.
		assertPageDisposition(t, rep.Pages, Page{Theme: "default", Method: "GET", Route: "/ai-chat/:id", Action: "AiChat/thread"}, DispositionUncovered)
	})

	t.Run("TemplateDispositions", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState()
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st)

		got := countDispositions(rep.Templates)
		want := map[Disposition]int{
			DispositionImplemented: 29,
			DispositionExcluded:    185,
			DispositionUncovered:   241,
		}
		if !dispositionsEqual(got, want) {
			t.Fatalf("template dispositions = %v, want %v", got, want)
		}

		assertTemplateDisposition(t, rep.Templates, Template{Theme: "default", Path: "html/vod/index.twig"}, DispositionImplemented)
		assertTemplateDisposition(t, rep.Templates, Template{Theme: "lulu", Path: "html/type/index.twig"}, DispositionImplemented)
		assertTemplateDisposition(t, rep.Templates, Template{Theme: "default", Path: "html/art/index.twig"}, DispositionUncovered)
		assertTemplateDisposition(t, rep.Templates, Template{Theme: "default", Path: "html/vod/rss.twig"}, DispositionExcluded)
		assertTemplateDisposition(t, rep.Templates, Template{Theme: "default", Path: "html/widget/header.twig"}, DispositionExcluded)
		assertTemplateDisposition(t, rep.Templates, Template{Theme: "kanju", Path: "html/short_drama/index.twig"}, DispositionUncovered)
		// P1 regression locks: the vod password-gate template is distinct
		// from the plain detail page and stays Uncovered in every theme.
		for _, theme := range []string{"default", "kanju", "lulu"} {
			assertTemplateDisposition(t, rep.Templates, Template{Theme: theme, Path: "html/vod/detail_pwd.twig"}, DispositionUncovered)
		}
	})

	t.Run("ComponentDispositions", func(t *testing.T) {
		inv := DefaultInventory()
		rep := BuildReport(inv, mustState(t))

		// The 346 page-builder-kit components are in scope (confirmed.md B04,
		// issues D06) but the Go-native builder has not landed: all Uncovered,
		// never Excluded, never Implemented.
		got := countDispositions(rep.Components)
		if got[DispositionUncovered] != 346 || got[DispositionImplemented] != 0 || got[DispositionExcluded] != 0 {
			t.Fatalf("component dispositions = %v, want 346 uncovered / 0 implemented / 0 excluded", got)
		}
	})

	t.Run("KnownMissingPagesAreUncovered", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState()
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st)

		// Every page whose action maps to one of the known-missing page types
		// must be Uncovered (never Implemented, never silently Excluded), in
		// every theme that lists it.
		for _, p := range inv.Pages {
			if isLangVariant(p.Route) {
				continue
			}
			pt, kind := pageTypeOf(p.Action)
			if kind != kindRenderPage || !containsString(uncoveredPageTypes, pt) {
				continue
			}
			r := rep.Pages[pageKey(p)]
			if r.Disposition == DispositionImplemented {
				t.Fatalf("page %q (%s/%s) classified implemented despite no SSR render entry", p.Action, p.Theme, pt)
			}
			if r.Disposition == DispositionExcluded {
				t.Fatalf("page %q (%s/%s) classified excluded (silent) — should be uncovered", p.Action, p.Theme, pt)
			}
			if r.Reason == "" {
				t.Fatalf("uncovered page %q missing reason", p.Action)
			}
		}
	})

	t.Run("NoSilentDrop", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState()
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st)
		if err := Validate(inv, rep); err != nil {
			t.Fatalf("Validate() = %v, want nil (every inventory item disposed)", err)
		}
	})

	t.Run("Summary", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState()
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st)
		t.Logf("pages: implemented=%d excluded=%d uncovered=%d",
			countDispositions(rep.Pages)[DispositionImplemented],
			countDispositions(rep.Pages)[DispositionExcluded],
			countDispositions(rep.Pages)[DispositionUncovered])
		t.Logf("templates: implemented=%d excluded=%d uncovered=%d",
			countDispositions(rep.Templates)[DispositionImplemented],
			countDispositions(rep.Templates)[DispositionExcluded],
			countDispositions(rep.Templates)[DispositionUncovered])
		t.Logf("components: uncovered=%d (PageBuilder 在范围内但 Go 原生组件/搭建器尚未落地；组件不等于整站：处置已闭环，搭建器实现归 D06)",
			countDispositions(rep.Components)[DispositionUncovered])
	})
}

// TestStateExtractionMatchesBaseline pins the real extraction results (真实调用点)
// so a future change that silently adds or removes a render entry is caught.
func TestStateExtractionMatchesBaseline(t *testing.T) {
	st, err := ExtractServerState()
	if err != nil {
		t.Fatalf("ExtractServerState(): %v", err)
	}

	// 33 .html template files across the three themes (1 shared page.html + 12
	// default + 10 kanju + 10 lulu; user has index/login/info = 3 files).
	if got := htmlFileCount(); got != 33 {
		t.Fatalf("total html files = %d, want 33", got)
	}
	// Page-types with an .html file: default 10, kanju 8, lulu 8.
	totalHTML := 0
	totalEntries := 0
	for _, theme := range themes {
		totalHTML += len(st.HTMLPages[theme])
		totalEntries += len(st.RenderEntries[theme])
	}
	if totalHTML != 26 {
		t.Fatalf("total html page-types = %d, want 26", totalHTML)
	}
	// Render-entry page-types: default 9, kanju 7, lulu 8 = 24. The two home
	// page-types without an entry are default and kanju (待联调).
	if totalEntries != 24 {
		t.Fatalf("total render entries = %d, want 24", totalEntries)
	}
}

// TestRenderEntryRequiresRenderAndEmbed enforces the "real render entry" bar: a
// directory that contains a non-test .go file WITHOUT a Render* function or
// without a //go:embed directive is not a render entry (it stays uncovered).
func TestRenderEntryRequiresRenderAndEmbed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "helper.go"), []byte("package x\nfunc Helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hasRenderEntryDir(dir) {
		t.Fatal("directory with only a helper .go file counted as render entry")
	}

	real := filepath.Join(dir, "real.go")
	if err := os.WriteFile(real, []byte("package x\n\n//go:embed page.html\nvar tpl string\n\nfunc Render() string { return tpl }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isRenderEntryFile(real) {
		t.Fatal("file declaring Render + //go:embed not recognised as render entry")
	}
	if !hasRenderEntryDir(dir) {
		t.Fatal("directory with a real render entry not detected")
	}
}

// htmlFileCount counts the .html template files under the SSR template tree:
// the shared page.html fallback plus the three-theme page templates.
func htmlFileCount() int {
	root := ssrTemplatesRoot()
	n := 0
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".html") {
			n++
		}
		return nil
	})
	return n
}

func mustState(t *testing.T) ServerState {
	t.Helper()
	st, err := ExtractServerState()
	if err != nil {
		t.Fatalf("ExtractServerState(): %v", err)
	}
	return st
}

func assertPageDisposition(t *testing.T, results map[string]Result, p Page, want Disposition) {
	t.Helper()
	r, ok := results[pageKey(p)]
	if !ok {
		t.Fatalf("page %s/%s missing from report", p.Route, p.Action)
	}
	if r.Disposition != want {
		t.Fatalf("page %s/%s disposition = %q, want %q (reason=%q)", p.Route, p.Action, r.Disposition, want, r.Reason)
	}
}

func assertTemplateDisposition(t *testing.T, results map[string]Result, tmpl Template, want Disposition) {
	t.Helper()
	r, ok := results[templateKey(tmpl)]
	if !ok {
		t.Fatalf("template %s/%s missing from report", tmpl.Theme, tmpl.Path)
	}
	if r.Disposition != want {
		t.Fatalf("template %s/%s disposition = %q, want %q (reason=%q)", tmpl.Theme, tmpl.Path, r.Disposition, want, r.Reason)
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func duplicatePageKeys(pages []Page) string {
	seen := map[string]bool{}
	for _, p := range pages {
		k := pageKey(p)
		if seen[k] {
			return k
		}
		seen[k] = true
	}
	return ""
}

func duplicateTemplateKeys(templates []Template) string {
	seen := map[string]bool{}
	for _, t := range templates {
		k := templateKey(t)
		if seen[k] {
			return k
		}
		seen[k] = true
	}
	return ""
}

func duplicateComponentKeys(components []Component) string {
	seen := map[string]bool{}
	for _, c := range components {
		k := componentKey(c)
		if seen[k] {
			return k
		}
		seen[k] = true
	}
	return ""
}
