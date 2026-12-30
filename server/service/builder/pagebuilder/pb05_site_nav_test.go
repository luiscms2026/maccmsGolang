package pagebuilder

import (
	"bytes"
	"errors"
	"io"
	"testing"

	sitenav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-site_nav-template-twig"
)

// TestPB05 is the PB05 entry: it locks the site_nav component wiring — the
// page-tree -> typed-props -> Resolved chain through the sitenav resolver,
// plus the header-bar delegation seam — under stable sub-test names so
// `go test -run '^TestPB05$'` selects every case instead of matching zero.
func TestPB05(t *testing.T) {
	t.Run("scaffold_produces_site_nav_block", testSiteNavScaffoldBlock)
	t.Run("resolve_defaults_match_component_json", testSiteNavResolveDefaults)
	t.Run("resolve_custom_props_and_type_ids", testSiteNavResolveCustom)
	t.Run("logo_chain", testSiteNavLogoChain)
	t.Run("type_ids_fallback_to_navbar", testSiteNavTypeIDsFallback)
	t.Run("illegal_props_rejected", testSiteNavIllegalProps)
	t.Run("render_delegates_to_header_renderer", testSiteNavRenderDelegates)
	t.Run("page_without_site_nav_is_noop", testSiteNavNoBlock)
}

func resolveSiteNav(t *testing.T, block map[string]any, rt SiteNavRuntime) sitenav.Resolved {
	t.Helper()
	r, err := ResolveSiteNav(block, rt)
	if err != nil {
		t.Fatalf("ResolveSiteNav: %v", err)
	}
	return r
}

func testSiteNavScaffoldBlock(t *testing.T) {
	page := NewScaffolder().DefaultPageForRoute("vod/detail", "preset-clean")
	block := FindSiteNavBlock(page)
	if block == nil {
		t.Fatal("vod/detail scaffold has no site_nav block in site_header")
	}
	if blockComponent(block) != "site_nav" {
		t.Fatalf("component = %q, want site_nav", blockComponent(block))
	}
	// The scaffolder emits site_nav with no props (empty map), so resolution
	// falls back to the component.json defaults.
	r, found, err := ResolveSiteNavPage(page, SiteNavRuntime{})
	if err != nil || !found {
		t.Fatalf("ResolveSiteNavPage = (%v, %v), want (true, nil)", found, err)
	}
	if r.Max != 8 || !r.ShowSearch {
		t.Fatalf("scaffold defaults = max %d show_search %v, want 8/true", r.Max, r.ShowSearch)
	}
}

func testSiteNavResolveDefaults(t *testing.T) {
	r := resolveSiteNav(t, map[string]any{"component": "site_nav"}, SiteNavRuntime{})
	if r.Max != 8 {
		t.Fatalf("max = %d, want 8", r.Max)
	}
	if !r.ShowSearch {
		t.Fatal("show_search = false, want true (default)")
	}
	if r.Logo != "" {
		t.Fatalf("logo = %q, want empty (default)", r.Logo)
	}
	if len(r.TypeIDs) != 0 {
		t.Fatalf("type_ids = %v, want empty", r.TypeIDs)
	}
}

func testSiteNavResolveCustom(t *testing.T) {
	block := map[string]any{
		"component": "site_nav",
		"props": map[string]any{
			"max":         12,
			"show_search": false,
			"type_ids":    []any{float64(3), float64(7)},
		},
	}
	r := resolveSiteNav(t, block, SiteNavRuntime{})
	if r.Max != 12 {
		t.Fatalf("max = %d, want 12", r.Max)
	}
	if r.ShowSearch {
		t.Fatal("show_search = true, want explicit false")
	}
	if len(r.TypeIDs) != 2 || r.TypeIDs[0] != 3 || r.TypeIDs[1] != 7 {
		t.Fatalf("type_ids = %v, want [3 7]", r.TypeIDs)
	}
}

func testSiteNavLogoChain(t *testing.T) {
	// props.logo wins over theme-design logo and site_logo.
	rt := SiteNavRuntime{
		Theme: sitenav.ThemeDesign{Logo: "theme-logo.png"},
		Site:  sitenav.SiteContext{SiteLogo: "site-logo.png"},
	}
	r := resolveSiteNav(t, map[string]any{
		"component": "site_nav",
		"props":     map[string]any{"logo": "props-logo.png"},
	}, rt)
	if r.Logo != "props-logo.png" {
		t.Fatalf("logo = %q, want props-logo.png", r.Logo)
	}

	// theme-design logo wins over site_logo.
	r = resolveSiteNav(t, map[string]any{"component": "site_nav"}, rt)
	if r.Logo != "theme-logo.png" {
		t.Fatalf("logo = %q, want theme-logo.png", r.Logo)
	}

	// site_logo is the last fallback.
	r = resolveSiteNav(t, map[string]any{"component": "site_nav"}, SiteNavRuntime{
		Site: sitenav.SiteContext{SiteLogo: "site-logo.png"},
	})
	if r.Logo != "site-logo.png" {
		t.Fatalf("logo = %q, want site-logo.png", r.Logo)
	}
}

func testSiteNavTypeIDsFallback(t *testing.T) {
	rt := SiteNavRuntime{Theme: sitenav.ThemeDesign{Navbar: sitenav.NavbarDesign{TypeIDs: []int{10, 11}}}}
	r := resolveSiteNav(t, map[string]any{"component": "site_nav"}, rt)
	if len(r.TypeIDs) != 2 || r.TypeIDs[0] != 10 || r.TypeIDs[1] != 11 {
		t.Fatalf("type_ids = %v, want navbar fallback [10 11]", r.TypeIDs)
	}
	// an explicit type_ids overrides the navbar fallback.
	block := map[string]any{"component": "site_nav", "props": map[string]any{"type_ids": []any{float64(5)}}}
	r = resolveSiteNav(t, block, rt)
	if len(r.TypeIDs) != 1 || r.TypeIDs[0] != 5 {
		t.Fatalf("type_ids = %v, want explicit [5]", r.TypeIDs)
	}
}

func testSiteNavIllegalProps(t *testing.T) {
	cases := []map[string]any{
		{"max": 21},             // above max 20
		{"max": -1},             // negative
		{"type_ids": []any{0}},  // non-positive
		{"type_ids": []any{-3}}, // non-positive
		{"type_ids": "1,2"},     // wrong shape
	}
	for _, props := range cases {
		block := map[string]any{"component": "site_nav", "props": props}
		if _, err := ResolveSiteNav(block, SiteNavRuntime{}); err == nil {
			t.Fatalf("ResolveSiteNav(%v) = nil error, want rejection", props)
		}
	}

	// max=0 is valid (unset -> default 8), not rejected.
	r := resolveSiteNav(t, map[string]any{"component": "site_nav", "props": map[string]any{"max": 0}}, SiteNavRuntime{})
	if r.Max != 8 {
		t.Fatalf("max=0 must resolve to default 8, got %d", r.Max)
	}
}

func testSiteNavRenderDelegates(t *testing.T) {
	block := map[string]any{"component": "site_nav", "props": map[string]any{"max": 12}}

	// nil header renderer: error, no fabricated header.
	var buf bytes.Buffer
	if err := RenderSiteNav(&buf, block, SiteNavRuntime{}, nil); err == nil {
		t.Fatal("RenderSiteNav with nil header renderer must error")
	}
	if buf.Len() != 0 {
		t.Fatalf("nil header renderer wrote %d bytes, want 0", buf.Len())
	}

	// a real header renderer receives the resolved params and writes output.
	var got sitenav.Resolved
	header := func(w io.Writer, p sitenav.Resolved) error {
		got = p
		_, err := w.Write([]byte("<header/>"))
		return err
	}
	var out bytes.Buffer
	if err := RenderSiteNav(&out, block, SiteNavRuntime{}, header); err != nil {
		t.Fatalf("RenderSiteNav: %v", err)
	}
	if out.String() != "<header/>" {
		t.Fatalf("header output = %q, want <header/>", out.String())
	}
	if got.Max != 12 || !got.ShowSearch {
		t.Fatalf("header renderer received Resolved = %+v, want max 12 show_search true", got)
	}

	// a header renderer error propagates.
	if err := RenderSiteNav(&bytes.Buffer{}, block, SiteNavRuntime{}, func(w io.Writer, p sitenav.Resolved) error {
		return errors.New("boom")
	}); err == nil || err.Error() != "boom" {
		t.Fatalf("header renderer error must propagate, got %v", err)
	}
}

func testSiteNavNoBlock(t *testing.T) {
	// np2 homepage header uses app_top_chrome, not site_nav.
	np2, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 seed missing")
	}
	if FindSiteNavBlock(np2) != nil {
		t.Fatal("preset-np2 seed must have no site_nav block")
	}
	r, found, err := ResolveSiteNavPage(np2, SiteNavRuntime{})
	if err != nil {
		t.Fatalf("ResolveSiteNavPage(np2) = error %v", err)
	}
	if found {
		t.Fatal("ResolveSiteNavPage(np2) must report found=false")
	}
	if r.Max != 0 || r.ShowSearch || r.Logo != "" || r.TypeIDs != nil {
		t.Fatalf("ResolveSiteNavPage(np2) returned %+v, want zero Resolved", r)
	}
}
