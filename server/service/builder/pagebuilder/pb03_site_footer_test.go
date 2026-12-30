package pagebuilder

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	sitefooter "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-site_footer-template-twig"
)

// TestPB03 is the PB03 entry: it locks the site_footer component wiring — the
// preset/page-tree -> typed-props -> HTML chain through the sitefooter
// component — under stable sub-test names so `go test -run '^TestPB03$'`
// selects every case instead of matching zero tests.
func TestPB03(t *testing.T) {
	t.Run("preset_seed_renders_footer", testSiteFooterPresetSeed)
	t.Run("props_defaults_match_component_json", testSiteFooterDefaults)
	t.Run("props_compact_and_explicit_false", testSiteFooterCompact)
	t.Run("runtime_routes_and_type_links", testSiteFooterRoutesAndTypes)
	t.Run("copyright_and_logo_chain", testSiteFooterCopyrightLogo)
	t.Run("illegal_props_rejected", testSiteFooterIllegalProps)
	t.Run("escaping_text_and_url", testSiteFooterEscaping)
	t.Run("page_without_footer_is_noop", testSiteFooterNoFooter)
}

func renderSiteFooterBlock(t *testing.T, block map[string]any, rt SiteFooterRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderSiteFooter(&buf, block, rt); err != nil {
		t.Fatalf("RenderSiteFooter: %v", err)
	}
	return buf.String()
}

// siteFooterRuntime returns a runtime with a site name, path_tpl and two type
// links so the nav section renders assertable content.
func siteFooterRuntime() SiteFooterRuntime {
	return SiteFooterRuntime{
		Context: sitefooter.Context{
			SiteName: "测试站",
			Path:     "/",
			PathTpl:  "/theme/",
		},
		Types: []sitefooter.TypeRow{
			{TypeID: 1, TypeName: "电影", URL: "/type/1"},
			{TypeID: 2, TypeName: "电视剧", URL: "/type/2"},
		},
	}
}

func testSiteFooterPresetSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindSiteFooterBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no site_footer block in footer region")
	}

	out := renderSiteFooterBlock(t, block, siteFooterRuntime())
	for _, want := range []string{
		`<link rel="stylesheet" href="/theme/page-builder-components/site_footer/style.css">`,
		`<footer class="pb-site-footer pb-site-footer--default" role="contentinfo">`,
		`<div class="pb-site-footer__accent" aria-hidden="true"></div>`,
		`class="pb-site-footer__nav"`,
		`href="/type/1"`, // type link
		`© 测试站`,          // copyright fallback (no explicit/global copyright)
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset seed render missing %q\nfull: %s", want, out)
		}
	}
	// seed props: variant default, so no compact modifier.
	if strings.Contains(out, "pb-site-footer--compact") {
		t.Fatal("preset-clean seed must render the default (non-compact) variant")
	}

	// the full page-tree entry renders the same block.
	var buf bytes.Buffer
	found, err := RenderSiteFooterPage(&buf, seed, siteFooterRuntime())
	if err != nil || !found {
		t.Fatalf("RenderSiteFooterPage = (%v, %v), want (true, nil)", found, err)
	}
	if buf.String() != out {
		t.Fatalf("RenderSiteFooterPage output differs from RenderSiteFooter")
	}
}

func testSiteFooterDefaults(t *testing.T) {
	// An empty block (no props) must fall back to the component.json defaults:
	// default variant, show_nav/show_friends/show_links true, type_limit 6.
	out := renderSiteFooterBlock(t, map[string]any{"component": "site_footer"}, siteFooterRuntime())
	if !strings.Contains(out, `pb-site-footer--default`) {
		t.Fatal("defaults: missing default variant")
	}
	if !strings.Contains(out, `class="pb-site-footer__nav"`) {
		t.Fatal("defaults: nav missing (show_nav default true)")
	}
	if strings.Contains(out, "pb-site-footer--compact") {
		t.Fatal("defaults: compact modifier present (variant default)")
	}
}

func testSiteFooterCompact(t *testing.T) {
	block := map[string]any{
		"component": "site_footer",
		"props": map[string]any{
			"variant":  "compact",
			"show_nav": false,
		},
	}
	out := renderSiteFooterBlock(t, block, siteFooterRuntime())
	if !strings.Contains(out, `pb-site-footer--compact`) {
		t.Fatal("compact variant missing the compact modifier")
	}
	if strings.Contains(out, `pb-site-footer--default`) {
		t.Fatal("compact variant must not carry the default modifier")
	}
	// show_nav=false hides the nav (both variants render nav only when true).
	if strings.Contains(out, `class="pb-site-footer__nav"`) || strings.Contains(out, `class="pb-site-footer__strip-nav"`) {
		t.Fatal("show_nav=false must hide the nav")
	}
}

func testSiteFooterRoutesAndTypes(t *testing.T) {
	// 7 types exceed the default type_limit (6), so the footer also renders the
	// "全部分类" link (map/index) — exercising every static route in one pass.
	types := make([]sitefooter.TypeRow, 7)
	for i := range types {
		types[i] = sitefooter.TypeRow{TypeID: i + 1, TypeName: "类目", URL: fmt.Sprintf("/type/%d", i+1)}
	}
	rt := SiteFooterRuntime{
		Context: sitefooter.Context{SiteName: "测试站", Path: "/", PathTpl: "/theme/"},
		Types:   types,
		Routes: sitefooter.Routes{
			MapIndex:   "/map/index",
			GbookIndex: "/gbook/index",
			RankIndex:  "/label/rank",
			TopicIndex: "/topic/index",
			VodLast:    "/vod/last",
			UserIndex:  "/user/index",
			UserFavs:   "/user/favs",
		},
	}
	block := map[string]any{"component": "site_footer"}
	out := renderSiteFooterBlock(t, block, rt)

	for _, want := range []string{
		`href="/type/1"`,
		`href="/map/index"`,
		`href="/gbook/index"`,
		`href="/label/rank"`,
		`href="/topic/index"`,
		`href="/vod/last"`,
		`href="/user/index"`,
		`href="/user/favs"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("routes/types: missing %q\nfull: %s", want, out)
		}
	}
	// type_limit=6 slices the 7 type links to 6 (plus the "全部分类" more link).
	if got := strings.Count(out, `class="pb-site-footer__links"`); got < 1 {
		t.Fatalf("footer nav groups missing, got %d", got)
	}
}

func testSiteFooterCopyrightLogo(t *testing.T) {
	// props.copyright wins over the theme design footer_copyright and the
	// "© site_name" fallback.
	rt := siteFooterRuntime()
	rt.ThemeDesign.FooterCopyright = "全局版权"
	out := renderSiteFooterBlock(t, map[string]any{
		"component": "site_footer",
		"props":     map[string]any{"copyright": "自定义版权"},
	}, rt)
	if !strings.Contains(out, "自定义版权") {
		t.Fatal("props.copyright must win over theme footer_copyright")
	}

	// theme footer_copyright wins over the "© site_name" fallback.
	out = renderSiteFooterBlock(t, map[string]any{"component": "site_footer"}, rt)
	if !strings.Contains(out, "全局版权") {
		t.Fatal("theme footer_copyright must win over the site-name fallback")
	}

	// no copyright anywhere -> "© site_name".
	out = renderSiteFooterBlock(t, map[string]any{"component": "site_footer"}, siteFooterRuntime())
	if !strings.Contains(out, "© 测试站") {
		t.Fatal("copyright fallback must render © + site name")
	}

	// a default-logo marker renders the shared brand lockup, not an <img>.
	out = renderSiteFooterBlock(t, map[string]any{
		"component": "site_footer",
		"props":     map[string]any{"logo": "https://x/logo.png"},
	}, siteFooterRuntime())
	if strings.Contains(out, `class="pb-site-footer__logo"`) {
		t.Fatal("default-logo marker must render the brand lockup, not an <img>")
	}
}

func testSiteFooterIllegalProps(t *testing.T) {
	rt := siteFooterRuntime()
	cases := []map[string]any{
		{"variant": "banana"}, // outside enum
		{"type_limit": 0},     // <= 0 dropped by the sanitizer
		{"type_limit": -3},
	}
	for _, props := range cases {
		block := map[string]any{"component": "site_footer", "props": props}
		var buf bytes.Buffer
		if err := RenderSiteFooter(&buf, block, rt); err == nil {
			t.Fatalf("RenderSiteFooter(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderSiteFooter(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}

	// legal props still render (sanity: rejection is input-specific).
	_ = renderSiteFooterBlock(t, map[string]any{
		"component": "site_footer",
		"props":     map[string]any{"variant": "compact", "type_limit": 8},
	}, rt)
}

func testSiteFooterEscaping(t *testing.T) {
	rt := siteFooterRuntime()
	// A hostile copyright and a javascript: friend link must be neutralized.
	out := renderSiteFooterBlock(t, map[string]any{
		"component": "site_footer",
		"props":     map[string]any{"copyright": `<script>alert(1)</script>`},
	}, rt)
	if strings.Contains(out, "<script>") {
		t.Fatal("copyright must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("copyright must render as escaped text")
	}

	rt2 := siteFooterRuntime()
	rt2.FriendLinks = []sitefooter.FriendLink{
		{LinkName: "x", LinkURL: "javascript:alert(1)", LinkType: 0},
	}
	out2 := renderSiteFooterBlock(t, map[string]any{"component": "site_footer"}, rt2)
	if strings.Contains(out2, `href="javascript:`) {
		t.Fatal("javascript: friend-link href must be neutralized")
	}
}

func testSiteFooterNoFooter(t *testing.T) {
	// np2 homepage has an empty footer region: no site_footer block.
	np2, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 seed missing")
	}
	if FindSiteFooterBlock(np2) != nil {
		t.Fatal("preset-np2 seed must have no site_footer block")
	}
	var buf bytes.Buffer
	found, err := RenderSiteFooterPage(&buf, np2, siteFooterRuntime())
	if err != nil {
		t.Fatalf("RenderSiteFooterPage(np2) = error %v", err)
	}
	if found {
		t.Fatal("RenderSiteFooterPage(np2) must report found=false")
	}
	if buf.Len() != 0 {
		t.Fatalf("RenderSiteFooterPage(np2) wrote %d bytes, want 0", buf.Len())
	}
}
