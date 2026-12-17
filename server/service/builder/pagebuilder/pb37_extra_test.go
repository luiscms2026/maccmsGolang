package pagebuilder

import (
	"context"
	"strings"
	"testing"
)

// testRouteSeeds locks P1#1 of the prior review: the single-page route seeds
// under presets/_shared/<route>.json are now embedded and read by the
// scaffolder, so art/index, art/show, manga/index and vod/index produce the
// seed content (not the hardcoded fallback).
func testRouteSeeds(t *testing.T) {
	sc := NewScaffolder()

	// art/index: seed content is novel_catalog; hero is empty (no fallback
	// novel_genre_nav).
	artIndex := sc.DefaultPageForRoute("art/index", "preset-clean")
	if blockByComponent(artIndex, "content", "novel_catalog") == nil {
		t.Error("art/index content missing novel_catalog (seed not applied)")
	}
	if blockByComponent(artIndex, "hero", "novel_genre_nav") != nil {
		t.Error("art/index hero should be empty (seed has no novel_genre_nav)")
	}

	// art/show: seed layout_mod = novel-home.
	artShow := sc.DefaultPageForRoute("art/show", "preset-clean")
	if artShow["layout_mod"] != "novel-home" {
		t.Errorf("art/show layout_mod = %v, want novel-home", artShow["layout_mod"])
	}

	// manga/index: seed manga_mosaic_hero / manga_home_spotlight carry bind=manga.
	mangaIndex := sc.DefaultPageForRoute("manga/index", "preset-clean")
	mosaic := blockByComponent(mangaIndex, "hero", "manga_mosaic_hero")
	if mosaic == nil {
		t.Fatal("manga/index hero missing manga_mosaic_hero")
	}
	if props, _ := mosaic["props"].(map[string]any); props["bind"] != "manga" {
		t.Errorf("manga_mosaic_hero bind = %v, want manga", props["bind"])
	}
	spot := blockByComponent(mangaIndex, "content", "manga_home_spotlight")
	if spot == nil {
		t.Fatal("manga/index content missing manga_home_spotlight")
	}
	if props, _ := spot["props"].(map[string]any); props["bind"] != "manga" {
		t.Errorf("manga_home_spotlight bind = %v, want manga", props["bind"])
	}

	// vod/index: seed section title = 最近更新.
	vodIndex := sc.DefaultPageForRoute("vod/index", "preset-clean")
	sec := blockByComponent(vodIndex, "content", "section")
	if sec == nil {
		t.Fatal("vod/index content missing section")
	}
	if props, _ := sec["props"].(map[string]any); props["title"] != "最近更新" {
		t.Errorf("vod/index section title = %v, want 最近更新", props["title"])
	}

	// Every seeded page's site_nav carries max/show_search/type_ids.
	nav := blockByComponent(vodIndex, "site_header", "site_nav")
	if nav == nil {
		t.Fatal("vod/index site_header missing site_nav")
	}
	navProps, _ := nav["props"].(map[string]any)
	for _, key := range []string{"max", "show_search", "type_ids"} {
		if _, ok := navProps[key]; !ok {
			t.Errorf("site_nav missing %s (seed not applied)", key)
		}
	}
}

// fakeWriter records the last PublishFiles call (PackageWriter seam).
type fakeWriter struct {
	files map[string]*string
	err   error
}

func (w *fakeWriter) PublishFiles(_ context.Context, _ string, files map[string]*string) error {
	w.files = files
	return w.err
}

// testPresetApplier locks P1#2: the PageBuilderPresetApplier port (shell CSS,
// np2 overlay, starter rebase with stale-file deletion, fixed player template
// backfill) and its PackageWriter seam.
func testPresetApplier(t *testing.T) {
	css, ok := MergeShellCssContent("preset-clean")
	if !ok || css == "" {
		t.Fatal("MergeShellCssContent(preset-clean) empty")
	}
	if !strings.Contains(css, "/* preset: preset-clean */") {
		t.Error("shell css missing preset separator comment")
	}

	a := NewPresetApplier(nil) // pure collectors need no writer

	np2 := a.CollectNp2StarterOverlayFiles()
	if len(np2) < 5 {
		t.Errorf("np2 overlay files = %d, want >= 5", len(np2))
	}
	if _, ok := np2["asset/css/np2-app.css"]; !ok {
		t.Error("np2 overlay missing asset/css/np2-app.css")
	}

	missing := a.MissingFixedPlayerTemplates([]string{"html/vod/player.twig"})
	for _, rel := range []string{"html/vod/player_pwd.twig", "html/vod/downer.twig", "html/vod/downer_pwd.twig"} {
		if _, ok := missing[rel]; !ok {
			t.Errorf("missing fixed player template %s", rel)
		}
	}
	if _, ok := missing["html/vod/player.twig"]; ok {
		t.Error("player.twig must not be listed (already exists)")
	}

	// preset-clean rebase: info.ini removed, shell css present, np2-only file
	// marked for deletion.
	changes := a.RebaseChanges("preset-clean", map[string]string{})
	if len(changes) == 0 {
		t.Fatal("RebaseChanges returned nothing")
	}
	if _, ok := changes["info.ini"]; ok {
		t.Error("info.ini should be removed from rebase")
	}
	if v, ok := changes["asset/css/pb-shell.css"]; !ok || v == nil {
		t.Error("pb-shell.css should be present (overwrite) under preset-clean")
	}
	if v, ok := changes["asset/css/np2-app.css"]; !ok || v != nil {
		t.Error("np2-app.css should be marked for deletion (nil) under preset-clean")
	}

	// preset-np2 rebase: np2-only file is present (overwrite), not deleted.
	changesNp2 := a.RebaseChanges("preset-np2", map[string]string{})
	if v, ok := changesNp2["asset/css/np2-app.css"]; !ok || v == nil {
		t.Error("np2-app.css should be present (non-nil) under preset-np2")
	}

	// ApplyShellToPackage without a writer is false (no fake success).
	if NewPresetApplier(nil).ApplyShellToPackage(context.Background(), "d", "preset-clean") {
		t.Error("ApplyShellToPackage should be false when no writer is wired")
	}

	// With a writer, ApplyShellToPackage writes asset/css/pb-shell.css.
	w := &fakeWriter{}
	aw := NewPresetApplier(w)
	if !aw.ApplyShellToPackage(context.Background(), "d", "preset-clean") {
		t.Fatal("ApplyShellToPackage returned false with a writer")
	}
	if w.files == nil {
		t.Fatal("writer not called")
	}
	if _, ok := w.files["asset/css/pb-shell.css"]; !ok {
		t.Error("writer missing asset/css/pb-shell.css")
	}
}

// testEnabledBool locks the enabledOf PHP-(bool) fix: 0 / "0" / "" / null are
// false, "false" and non-zero numbers are true.
func testEnabledBool(t *testing.T) {
	if enabledOf(map[string]any{}) != true {
		t.Error("absent enabled should default to true")
	}
	for _, c := range []struct {
		in   any
		want bool
	}{
		{0, false},
		{"0", false},
		{"", false},
		{nil, false},
		{false, false},
		{0.0, false},
		{"false", true},
		{2, true},
		{"yes", true},
		{true, true},
	} {
		if got := enabledOf(map[string]any{"enabled": c.in}); got != c.want {
			t.Errorf("enabledOf(%#v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// testAdsGridIdFallback locks the sanitizeAdsGridItems fix: an id that strips
// to empty (e.g. "!!!") falls back to ad_N.
func testAdsGridIdFallback(t *testing.T) {
	rows := []any{
		map[string]any{"id": "!!!", "label": "x", "href": "", "cover": ""},
	}
	out, _ := sanitizeAdsGridItems(rows).([]map[string]any)
	if len(out) != 1 {
		t.Fatalf("ads grid items = %d, want 1", len(out))
	}
	if out[0]["id"] != "ad_1" {
		t.Errorf("id = %v, want ad_1", out[0]["id"])
	}
}

// testNoDraftAliasing locks the nested-map aliasing fix: mutating the sanitized
// output's layout_compile / twig_sets must not change the input draft.
func testNoDraftAliasing(t *testing.T) {
	s := NewSanitizer()
	draft := mustJSON(t, `{
		"template": "index/index",
		"layout_compile": {"site_header": true},
		"twig_sets": {"np2_tab": "home"},
		"regions": {"content": [{"component": "section", "props": {}}]}
	}`)
	res := s.SanitizeHomepageStep(map[string]any{"page": draft}, nil)
	page := asPage(res["page"])
	if page == nil {
		t.Fatal("page missing")
	}
	if lc, ok := page["layout_compile"].(map[string]any); ok {
		lc["site_header"] = false
	}
	if ts, ok := page["twig_sets"].(map[string]any); ok {
		ts["np2_tab"] = "changed"
	}
	draftLC, _ := draft["layout_compile"].(map[string]any)
	if draftLC["site_header"] != true {
		t.Fatal("output layout_compile mutation leaked into input draft")
	}
	draftTs, _ := draft["twig_sets"].(map[string]any)
	if draftTs["np2_tab"] != "home" {
		t.Fatal("output twig_sets mutation leaked into input draft")
	}
}
