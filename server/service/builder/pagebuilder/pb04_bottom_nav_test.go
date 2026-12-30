package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	bottomnav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-bottom_nav-template-twig"
)

// TestPB04 is the PB04 entry: it locks the bottom_nav component wiring — the
// preset/page-tree -> typed-props -> HTML chain through the bottomnav
// component — under stable sub-test names so `go test -run '^TestPB04$'`
// selects every case instead of matching zero tests.
func TestPB04(t *testing.T) {
	t.Run("preset_seed_renders_bottom_nav", testBottomNavPresetSeed)
	t.Run("props_defaults_match_component_json", testBottomNavDefaults)
	t.Run("props_custom_items", testBottomNavCustomItems)
	t.Run("routes_and_module_label_rename", testBottomNavRoutesAndLabel)
	t.Run("illegal_props_rejected", testBottomNavIllegalProps)
	t.Run("escaping_label_and_url", testBottomNavEscaping)
	t.Run("page_without_bottom_nav_is_noop", testBottomNavNoBlock)
}

func renderBottomNavBlock(t *testing.T, block map[string]any, rt BottomNavRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderBottomNav(&buf, block, rt); err != nil {
		t.Fatalf("RenderBottomNav: %v", err)
	}
	return buf.String()
}

// bottomNavRuntime returns a runtime with the default path and routes.
func bottomNavRuntime() BottomNavRuntime {
	return BottomNavRuntime{
		Context: bottomnav.Context{Path: "/"},
	}
}

func testBottomNavPresetSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindBottomNavBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no bottom_nav block in footer region")
	}

	out := renderBottomNavBlock(t, block, bottomNavRuntime())
	for _, want := range []string{
		`<nav class="pb-bottom-nav" data-component="bottom_nav" data-pb-bottom-nav`,
		`data-lang-aria-label="string_bottom_nav"`,
		`data-pb-bottom-nav-item="home"`,
		`data-pb-bottom-nav-item="video"`,
		`data-pb-bottom-nav-item="novel"`,
		`data-pb-bottom-nav-item="manga"`,
		`data-pb-bottom-nav-item="me"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset seed render missing %q\nfull: %s", want, out)
		}
	}
	// five default items -> --pb-bnav-n: 5.
	if !strings.Contains(out, `--pb-bnav-n: 5`) {
		t.Fatal("preset seed must render 5 default items")
	}

	// the full page-tree entry renders the same block.
	var buf bytes.Buffer
	found, err := RenderBottomNavPage(&buf, seed, bottomNavRuntime())
	if err != nil || !found {
		t.Fatalf("RenderBottomNavPage = (%v, %v), want (true, nil)", found, err)
	}
	if buf.String() != out {
		t.Fatalf("RenderBottomNavPage output differs from RenderBottomNav")
	}
}

func testBottomNavDefaults(t *testing.T) {
	// An empty block (no props) falls back to the five kit defaults.
	out := renderBottomNavBlock(t, map[string]any{"component": "bottom_nav"}, bottomNavRuntime())
	if !strings.Contains(out, `--pb-bnav-n: 5`) {
		t.Fatal("defaults: expected 5 default items")
	}
	for _, want := range []string{
		`data-pb-bottom-nav-item="home"`,
		`data-pb-bottom-nav-item="video"`,
		`data-pb-bottom-nav-item="novel"`,
		`data-pb-bottom-nav-item="manga"`,
		`data-pb-bottom-nav-item="me"`,
		`data-lang="string_home"`, // home label carries its i18n key
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("defaults: missing %q\nfull: %s", want, out)
		}
	}
}

func testBottomNavCustomItems(t *testing.T) {
	block := map[string]any{
		"component": "bottom_nav",
		"props": map[string]any{
			"items": []any{
				map[string]any{"id": "home", "label": "片库", "href": "/home", "icon": "home"},
				map[string]any{"id": "rank", "label": "排行", "href": "/rank", "icon": "grid"},
			},
		},
	}
	out := renderBottomNavBlock(t, block, bottomNavRuntime())
	if !strings.Contains(out, `--pb-bnav-n: 2`) {
		t.Fatal("custom items: expected 2 items")
	}
	for _, want := range []string{
		`href="/home"`,
		`href="/rank"`,
		`data-pb-bottom-nav-item="rank"`,
		`pb-bottom-nav__icon--grid`,
		">片库<",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("custom items: missing %q\nfull: %s", want, out)
		}
	}
	// a custom label (片库) must NOT carry a data-lang key (no load-time flash).
	if strings.Contains(out, `data-lang="string_home"`) {
		t.Fatal("custom label must not be given a data-lang key")
	}
}

func testBottomNavRoutesAndLabel(t *testing.T) {
	// Empty hrefs resolve to the semantic default routes; the 小说 module label
	// follows the admin rename.
	rt := BottomNavRuntime{
		Context: bottomnav.Context{Path: "/", UserAuthExternalURL: "https://member.example.com/"},
		Routes:  bottomnav.DefaultRoutes(),
		ModuleLabels: bottomnav.ModuleLabels{
			Art:   bottomnav.ModuleLabel{Name: "文学", Lang: ""},
			Manga: bottomnav.ModuleLabel{Name: "漫画", Lang: "string_manga"},
		},
	}
	out := renderBottomNavBlock(t, map[string]any{"component": "bottom_nav"}, rt)

	for _, want := range []string{
		`href="/vod/index"`,                  // video default route
		`href="/art/index"`,                  // novel default route
		`href="/manga/index"`,                // manga default route
		`href="https://member.example.com/"`, // me -> external member URL
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("routes: missing %q\nfull: %s", want, out)
		}
	}
	// the renamed 小说 label (文学) with no data-lang key.
	if !strings.Contains(out, ">文学<") {
		t.Fatal("renamed art module label must render 文学")
	}
	if strings.Contains(out, `data-lang="string_art"`) {
		t.Fatal("renamed art module must not carry data-lang=string_art")
	}
	// me with an external member URL carries target=_blank rel=noopener.
	if !strings.Contains(out, `target="_blank" rel="noopener noreferrer"`) {
		t.Fatal("me with external member URL must carry target=_blank rel=noopener")
	}
}

func testBottomNavIllegalProps(t *testing.T) {
	rt := bottomNavRuntime()
	cases := []map[string]any{
		{"items": []any{map[string]any{"id": "", "label": "x"}}},    // empty id
		{"items": []any{map[string]any{"id": "a b", "label": "x"}}}, // id with space
		{"items": []any{map[string]any{"id": "x", "icon": "nope"}}}, // unknown icon
		{"items": "not-an-array"},                                   // wrong shape
		{"items": []any{ // 7 items exceed the 6-row cap
			map[string]any{"id": "a"}, map[string]any{"id": "b"}, map[string]any{"id": "c"},
			map[string]any{"id": "d"}, map[string]any{"id": "e"}, map[string]any{"id": "f"},
			map[string]any{"id": "g"},
		}},
	}
	for _, props := range cases {
		block := map[string]any{"component": "bottom_nav", "props": props}
		var buf bytes.Buffer
		if err := RenderBottomNav(&buf, block, rt); err == nil {
			t.Fatalf("RenderBottomNav(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderBottomNav(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}

	// legal props still render (sanity: rejection is input-specific).
	_ = renderBottomNavBlock(t, map[string]any{
		"component": "bottom_nav",
		"props": map[string]any{"items": []any{
			map[string]any{"id": "home", "label": "首页", "href": "", "icon": "home"},
		}},
	}, rt)
}

func testBottomNavEscaping(t *testing.T) {
	rt := bottomNavRuntime()
	block := map[string]any{
		"component": "bottom_nav",
		"props": map[string]any{
			"items": []any{
				map[string]any{"id": "x", "label": `<script>alert(1)</script>`, "href": "javascript:alert(1)", "icon": "home"},
			},
		},
	}
	out := renderBottomNavBlock(t, block, rt)
	if strings.Contains(out, "<script>") {
		t.Fatal("label must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("label must render as escaped text")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testBottomNavNoBlock(t *testing.T) {
	// np2 homepage has an empty footer region: no bottom_nav block.
	np2, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 seed missing")
	}
	if FindBottomNavBlock(np2) != nil {
		t.Fatal("preset-np2 seed must have no bottom_nav block")
	}
	var buf bytes.Buffer
	found, err := RenderBottomNavPage(&buf, np2, bottomNavRuntime())
	if err != nil {
		t.Fatalf("RenderBottomNavPage(np2) = error %v", err)
	}
	if found {
		t.Fatal("RenderBottomNavPage(np2) must report found=false")
	}
	if buf.Len() != 0 {
		t.Fatalf("RenderBottomNavPage(np2) wrote %d bytes, want 0", buf.Len())
	}
}
