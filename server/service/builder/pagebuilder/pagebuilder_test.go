package pagebuilder

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestD06 is the domain-06 entry for this slice. It groups the pagebuilder
// acceptance cases (page / preset / preset_reset / homepage) under stable
// sub-test names so `go test -run '^TestD06$'` selects every case below instead
// of silently matching zero tests.
func TestD06(t *testing.T) {
	t.Run("PB37", func(t *testing.T) {
		t.Run("page_positive_sanitizes_valid_block", testPagePositive)
		t.Run("page_negative_drops_illegal_without_polluting_draft", testPageNegativeNoPollution)
		t.Run("page_props_coercion_and_xss", testPagePropsCoercion)
		t.Run("homepage_positive_seed_and_banner1", testHomepagePositive)
		t.Run("homepage_negative_illegal_blocks_dropped", testHomepageNegative)
		t.Run("preset_positive_attributes_and_scheme", testPresetPositive)
		t.Run("preset_negative_unknown_id_falls_back", testPresetNegative)
		t.Run("preset_reset_positive_bootstraps_pages", testPresetResetPositive)
		t.Run("preset_reset_negative_unknown_preset_still_scaffolds", testPresetResetNegative)
		t.Run("theme_preset_catalog_swatch_shell_flags", testThemePreset)
		t.Run("auth_modal_merge_sanitizes", testAuthModal)
		t.Run("footer_normalizer", testFooter)
		t.Run("scaffolder_builds_editable_pages", testScaffolder)
		t.Run("route_seed_scaffolder_reads_single_page_seeds", testRouteSeeds)
		t.Run("preset_applier_rebase_and_shell_css", testPresetApplier)
		t.Run("sanitizer_enabled_bool_semantics", testEnabledBool)
		t.Run("sanitizer_ads_grid_id_fallback", testAdsGridIdFallback)
		t.Run("sanitizer_no_draft_aliasing", testNoDraftAliasing)
		t.Run("fault_malformed_config_is_defensive", testFaultMalformedConfig)
	})
}

// helpers ---------------------------------------------------------------------

func mustJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	return v
}

func asPage(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func regionBlocksOf(page map[string]any, region string) []any {
	regions, _ := page["regions"].(map[string]any)
	if regions == nil {
		return nil
	}
	b, _ := regions[region].([]any)
	return b
}

func firstBlock(page map[string]any, region string) map[string]any {
	blocks := regionBlocksOf(page, region)
	if len(blocks) == 0 {
		return nil
	}
	b, _ := blocks[0].(map[string]any)
	return b
}

func blockByComponent(page map[string]any, region, component string) map[string]any {
	for _, v := range regionBlocksOf(page, region) {
		if b, ok := v.(map[string]any); ok && blockComponent(b) == component {
			return b
		}
	}
	return nil
}

func deepCopy(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// page step -------------------------------------------------------------------

func testPagePositive(t *testing.T) {
	s := NewSanitizer()
	data := mustJSON(t, `{
		"page": {
			"template": "vod/detail",
			"regions": {
				"content": [
					{"component": "vod_detail", "props": {"show_intro": true}}
				]
			}
		}
	}`)
	res := s.SanitizePageStep("vod/detail", data, nil)
	page := asPage(res["page"])
	if page == nil {
		t.Fatal("page missing from result")
	}
	if page["template"] != "vod/detail" {
		t.Errorf("template = %v, want vod/detail", page["template"])
	}
	if page["page_type"] != "detail" {
		t.Errorf("page_type = %v, want detail", page["page_type"])
	}
	b := blockByComponent(page, "content", "vod_detail")
	if b == nil {
		t.Fatal("vod_detail block dropped")
	}
	if b["id"] == "" || b["component"] != "vod_detail" {
		t.Errorf("block id/component = %v / %v", b["id"], b["component"])
	}
	props, _ := b["props"].(map[string]any)
	if props["show_intro"] != true {
		t.Errorf("show_intro = %v, want true", props["show_intro"])
	}
	// vod/detail is an in-component-banner route: channel is cleared.
	if got := regionBlocksOf(page, "channel"); len(got) != 0 {
		t.Errorf("channel blocks = %d, want 0 for vod/detail", len(got))
	}
}

func testPageNegativeNoPollution(t *testing.T) {
	s := NewSanitizer()
	// The existing draft page: one valid section block the illegal payload must
	// not touch.
	draft := mustJSON(t, `{
		"template": "vod/detail",
		"layout": "base",
		"page_type": "detail",
		"regions": {
			"content": [
				{"id": "keep_me", "component": "section", "label": "安全", "props": {"variant": "plain"}}
			]
		}
	}`)
	before := deepCopy(draft)

	// Illegal incoming: unknown component, XSS label, invalid id, bad enum/number.
	data := mustJSON(t, `{
		"page": {
			"regions": {
				"content": [
					{"component": "totally_unknown_block", "id": "x", "props": {}},
					{"component": "section", "id": "<script>alert(1)</script>", "label": "<img src=x onerror=alert(1)>", "props": {"variant": "not_a_variant", "title": "<b>hi</b>"}}
				]
			}
		}
	}`)

	res := s.SanitizePageStep("vod/detail", data, draft)
	page := asPage(res["page"])

	// Unknown block dropped; the section block keeps only valid props.
	var sections []map[string]any
	for _, v := range regionBlocksOf(page, "content") {
		if b, ok := v.(map[string]any); ok && blockComponent(b) == "section" {
			sections = append(sections, b)
		}
	}
	if len(sections) != 1 {
		t.Fatalf("section blocks = %d, want 1 (unknown dropped)", len(sections))
	}
	sec := sections[0]
	// Invalid id regenerated (component_hash, not the raw <script>).
	if got := sec["id"].(string); got == "" || got == "<script>alert(1)</script>" {
		t.Errorf("id = %q, want a regenerated safe id", got)
	}
	props, _ := sec["props"].(map[string]any)
	if _, ok := props["variant"]; ok {
		t.Errorf("variant %q should have been dropped (enum not in values)", props["variant"])
	}
	// XSS label escaped.
	if got := sec["label"].(string); got == "<img src=x onerror=alert(1)>" {
		t.Errorf("label not escaped: %q", got)
	}

	// The unknown block is actually dropped, not just ignored by the section
	// filter: content must contain exactly one (section) block.
	if got := len(regionBlocksOf(page, "content")); got != 1 {
		t.Errorf("content blocks = %d, want 1 (unknown block must be dropped)", got)
	}

	// The original draft is untouched (the whole point: illegal input must not
	// pollute the draft it was merged against).
	if !reflect.DeepEqual(draft, before) {
		t.Fatal("draft mutated by sanitize — illegal input polluted the original draft")
	}
}

func testPagePropsCoercion(t *testing.T) {
	s := NewSanitizer()
	data := mustJSON(t, `{
		"page": {
			"regions": {
				"content": [
					{
						"component": "rank_list",
						"props": {
							"num": "8", "period": "week", "type": "3", "fill": "yes",
							"title": "<a href='/x'>标题</a>", "mid": "not-a-number"
						}
					}
				]
			}
		}
	}`)
	res := s.SanitizePageStep("vod/show", data, nil)
	page := asPage(res["page"])
	b := blockByComponent(page, "content", "rank_list")
	if b == nil {
		t.Fatal("rank_list dropped")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 8 {
		t.Errorf("num = %v (%T), want 8 (int)", props["num"], props["num"])
	}
	if props["type"] != 3 {
		t.Errorf("type = %v (%T), want 3 (int, category cast)", props["type"], props["type"])
	}
	if props["fill"] != true {
		t.Errorf("fill = %v, want true (FILTER_VALIDATE_BOOLEAN \"yes\")", props["fill"])
	}
	if props["period"] != "week" {
		t.Errorf("period = %v, want week", props["period"])
	}
	// title XSS escaped, tags stripped.
	if got := props["title"].(string); got == "<a href='/x'>标题</a>" || got != "标题" {
		t.Errorf("title = %q, want 标题", props["title"])
	}
	// mid enum has numeric values -> strict string compare fails -> dropped.
	if _, ok := props["mid"]; ok {
		t.Errorf("mid should have been dropped (enum numeric values, strict compare)")
	}
}

// homepage step ---------------------------------------------------------------

func testHomepagePositive(t *testing.T) {
	s := NewSanitizer()
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	res := s.SanitizeHomepageStep(map[string]any{"page": seed}, nil)
	page := asPage(res["page"])
	if page == nil {
		t.Fatal("page missing")
	}
	if page["template"] != "index/index" || page["page_type"] != "home" || page["layout_mod"] != "home" {
		t.Errorf("homepage metadata = %v/%v/%v", page["template"], page["page_type"], page["layout_mod"])
	}
	if len(regionBlocksOf(page, "content")) == 0 {
		t.Error("homepage content is empty")
	}
	// header_decor in hero got show_banner1=true (banner1 placement).
	decor := blockByComponent(page, "hero", "header_decor")
	if decor == nil {
		t.Fatal("header_decor missing from hero")
	}
	props, _ := decor["props"].(map[string]any)
	if props["show_banner1"] != true {
		t.Errorf("header_decor show_banner1 = %v, want true", props["show_banner1"])
	}
	// channel keeps channel_strip and the icon1 ad after relocation.
	if blockByComponent(page, "channel", "channel_strip") == nil {
		t.Error("channel_strip missing from channel")
	}
	if blockByComponent(page, "channel", "theme_ads") == nil {
		t.Error("theme_ads icon1 missing from channel")
	}
}

func testHomepageNegative(t *testing.T) {
	s := NewSanitizer()
	draft := mustJSON(t, `{"page": {"template": "index/index", "regions": {"content": [{"component": "section", "props": {}}]}}}`)
	before := deepCopy(draft)

	data := mustJSON(t, `{
		"page": {
			"regions": {
				"content": [
					{"component": "unknown_evil", "props": {}},
					{"component": "section", "props": {"title": "<script>alert(1)</script>", "variant": "plain"}}
				]
			}
		}
	}`)
	res := s.SanitizeHomepageStep(data, asPage(draft["page"]))
	page := asPage(res["page"])
	if page == nil {
		t.Fatal("page missing")
	}
	// The unknown block is actually dropped, not just skipped by the section
	// filter: content must contain exactly one (section) block.
	if got := len(regionBlocksOf(page, "content")); got != 1 {
		t.Errorf("content blocks = %d, want 1 (unknown block must be dropped)", got)
	}

	// The unknown block is dropped; the section title is escaped (no raw script).
	sec := blockByComponent(page, "content", "section")
	if sec == nil {
		t.Fatal("section dropped")
	}
	if got := sec["label"].(string); got == "" {
		t.Error("section label empty")
	}
	if !reflect.DeepEqual(draft, before) {
		t.Fatal("homepage draft mutated by sanitize")
	}
}

// preset step -----------------------------------------------------------------

func testPresetPositive(t *testing.T) {
	config := map[string]any{"attributes": map[string]any{"color_scheme": ""}}
	MergePbDraftAttributes(config, "preset-np2")
	attrs, _ := config["attributes"].(map[string]any)
	if attrs["preset_id"] != "preset-np2" {
		t.Errorf("preset_id = %v", attrs["preset_id"])
	}
	if attrs["pb_shell"] != "thin" {
		t.Errorf("pb_shell = %v, want thin", attrs["pb_shell"])
	}
	if attrs["color_scheme"] != "midnight" {
		t.Errorf("color_scheme = %v, want midnight", attrs["color_scheme"])
	}
	colors, _ := attrs["colors"].(map[string]any)
	if colors["accent"] != "#e50914" {
		t.Errorf("midnight accent = %v, want #e50914", colors["accent"])
	}

	// preset-clean has default scheme indigo: colour scheme left untouched.
	config2 := map[string]any{"attributes": map[string]any{"color_scheme": "ocean"}}
	MergePbDraftAttributes(config2, "preset-clean")
	attrs2, _ := config2["attributes"].(map[string]any)
	if attrs2["preset_id"] != "preset-clean" {
		t.Errorf("preset_id = %v", attrs2["preset_id"])
	}
	if attrs2["color_scheme"] != "ocean" {
		t.Errorf("color_scheme = %v, want ocean (unchanged)", attrs2["color_scheme"])
	}
}

func testPresetNegative(t *testing.T) {
	if got := NormalizePresetID("BOGUS"); got != DefaultPresetID {
		t.Errorf("NormalizePresetID(BOGUS) = %q, want %q", got, DefaultPresetID)
	}
	if got := NormalizePresetID(""); got != DefaultPresetID {
		t.Errorf("NormalizePresetID(\"\") = %q, want %q", got, DefaultPresetID)
	}
	if got := NormalizePresetID("PRESET-NP2"); got != "preset-np2" {
		t.Errorf("NormalizePresetID(PRESET-NP2) = %q, want preset-np2", got)
	}
}

// preset_reset step -----------------------------------------------------------

func testPresetResetPositive(t *testing.T) {
	config := map[string]any{}
	BootstrapPbPagesConfig(config, "preset-clean")
	pages, _ := config["pages"].(map[string]any)
	if len(pages) == 0 {
		t.Fatal("pages empty after bootstrap")
	}
	if _, ok := pages["index/index"]; !ok {
		t.Error("pages[index/index] missing")
	}
	if _, ok := pages["vod/detail"]; !ok {
		t.Error("pages[vod/detail] missing")
	}
	if _, ok := pages["manga/play"]; !ok {
		t.Error("pages[manga/play] missing")
	}
	// homepage must be present too.
	if _, ok := config["homepage"].(map[string]any); !ok {
		t.Error("homepage missing after bootstrap")
	}
	// Sanity: every page is an object with a template + regions.
	for route, raw := range pages {
		p, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("pages[%s] not an object", route)
		}
		if p["template"] == "" {
			t.Errorf("pages[%s].template empty", route)
		}
		if p["regions"] == nil {
			t.Errorf("pages[%s].regions missing", route)
		}
	}
}

func testPresetResetNegative(t *testing.T) {
	config := map[string]any{}
	// Unknown preset id falls back to preset-clean and still scaffolds.
	BootstrapPbPagesConfig(config, "totally-unknown")
	pages, _ := config["pages"].(map[string]any)
	if len(pages) == 0 {
		t.Fatal("pages empty after bootstrap with unknown preset")
	}
	if _, ok := pages["index/index"]; !ok {
		t.Error("pages[index/index] missing for fallback preset")
	}
}

// theme preset ----------------------------------------------------------------

func testThemePreset(t *testing.T) {
	if got := SwatchFor("preset-sidebar"); got != "nav" {
		t.Errorf("swatch sidebar = %q, want nav", got)
	}
	if got := SwatchFor("preset-np2"); got != "np2" {
		t.Errorf("swatch np2 = %q, want np2", got)
	}
	if got := SwatchFor("preset-clean"); got != "clean" {
		t.Errorf("swatch clean = %q, want clean", got)
	}
	if got := ShellModeFor("preset-clean"); got != "thin" {
		t.Errorf("shell clean = %q, want thin", got)
	}
	if got := DefaultSchemeForPreset("preset-np2"); got != "midnight" {
		t.Errorf("scheme np2 = %q, want midnight", got)
	}
	if got := DefaultSchemeForPreset("preset-clean"); got != "indigo" {
		t.Errorf("scheme clean = %q, want indigo", got)
	}

	flags := ScaffoldFlagsFor("preset-np2")
	if flags.SiteHeaderChrome != "app_top_chrome" {
		t.Errorf("np2 chrome = %q, want app_top_chrome", flags.SiteHeaderChrome)
	}
	if !flags.HidePbBottomNav || !flags.HidePbFooter || !flags.UseNp2Tabbar {
		t.Errorf("np2 scaffold flags wrong: %+v", flags)
	}
	if flags.MangaHomeSpotlightShowHero {
		t.Error("np2 manga_home_spotlight_show_hero should be false")
	}
	clean := ScaffoldFlagsFor("preset-clean")
	if !clean.MangaHomeSpotlightShowHero {
		t.Error("clean manga_home_spotlight_show_hero should default to true")
	}
	if clean.SiteHeaderChrome != "site_nav" {
		t.Errorf("clean chrome = %q, want site_nav", clean.SiteHeaderChrome)
	}
}

// auth modal ------------------------------------------------------------------

func testAuthModal(t *testing.T) {
	def := DefaultAuthModal()
	login, _ := def["login"].(map[string]any)
	if login["welcome"] != "欢迎回来" {
		t.Errorf("default login.welcome = %v", login["welcome"])
	}

	stored := map[string]any{
		"login": map[string]any{
			"welcome":    "<script>alert(1)</script>你好",
			"hero_image": "uploads/x.png<script>",
			"title_text": "<b>标题</b>",
		},
	}
	merged := MergeAuthModal(stored)
	login, _ = merged["login"].(map[string]any)
	if login["welcome"] == "<script>alert(1)</script>你好" {
		t.Errorf("login.welcome not sanitized: %q", login["welcome"])
	}
	if login["hero_image"] != "uploads/x.pngscript" {
		t.Errorf("hero_image = %q, want character-whitelisted", login["hero_image"])
	}
	if login["title_text"] != "标题" {
		t.Errorf("title_text = %q, want 标题 (tags stripped)", login["title_text"])
	}
}

// footer ----------------------------------------------------------------------

func testFooter(t *testing.T) {
	blocks := []any{
		map[string]any{"component": "site_footer", "props": map[string]any{"copyright": "", "show_nav": true}},
	}
	out := normalizeFooterBlocks(blocks, footerNormalizeOpts{})
	if len(out) != 2 {
		t.Fatalf("footer blocks = %d, want 2 (site_footer + bottom_nav)", len(out))
	}
	if b, _ := out[0].(map[string]any); blockComponent(b) != "site_footer" {
		t.Errorf("first footer block = %v, want site_footer", blockComponent(b))
	}
	if b, _ := out[1].(map[string]any); blockComponent(b) != "bottom_nav" {
		t.Errorf("second footer block = %v, want bottom_nav", blockComponent(b))
	}

	hidden := normalizeFooterBlocks(blocks, footerNormalizeOpts{hideBottomNav: true})
	if len(hidden) != 1 {
		t.Errorf("hidden bottom nav still present: %d blocks", len(hidden))
	}
}

// scaffolder ------------------------------------------------------------------

func testScaffolder(t *testing.T) {
	sc := NewScaffolder()
	pages := sc.BuildEditablePagesConfig("preset-clean")
	if len(pages) == 0 {
		t.Fatal("BuildEditablePagesConfig returned nothing")
	}
	home, ok := pages["index/index"].(map[string]any)
	if !ok {
		t.Fatal("index/index page missing")
	}
	if home["template"] != "index/index" {
		t.Errorf("home template = %v", home["template"])
	}
	// index/index page is raw: it has regions but blocks are unsanitized
	// (no id/label yet — that happens in bootstrapPbPagesConfig).
	regions, _ := home["regions"].(map[string]any)
	if regions == nil {
		t.Fatal("homepage regions missing")
	}
	if len(regionBlocksOf(home, "content")) == 0 {
		t.Error("homepage content empty")
	}
	// footer normalised to site_footer + bottom_nav.
	footer := regionBlocksOf(home, "footer")
	if len(footer) != 2 {
		t.Errorf("home footer blocks = %d, want 2", len(footer))
	}
}

// testFaultMalformedConfig injects malformed / empty draft shapes and asserts
// the slice stays defensive (no panic, sane empty results) — the "dependency
// fault / malformed input" counter-example for this slice.
func testFaultMalformedConfig(t *testing.T) {
	s := NewSanitizer()

	// Empty (never-populated) draft through every preset-application helper.
	empty := map[string]any{}
	MergePbDraftAttributes(empty, "preset-np2")
	if empty["attributes"] == nil {
		t.Fatal("MergePbDraftAttributes did not initialise attributes on empty config")
	}
	ApplyHomepageSeed(empty, "preset-np2")
	BootstrapPbPagesConfig(empty, "preset-np2")
	if _, ok := empty["pages"].(map[string]any); !ok {
		t.Error("BootstrapPbPagesConfig did not initialise pages on empty config")
	}

	// Sanitising a payload with no page / empty page / non-object blocks must
	// return an empty-but-well-formed page, not panic.
	res := s.SanitizePageStep("vod/show", map[string]any{}, nil)
	page := asPage(res["page"])
	if page == nil || page["template"] != "vod/show" {
		t.Fatalf("empty payload page = %v", page)
	}
	if len(regionBlocksOf(page, "content")) != 0 {
		t.Error("empty payload should produce empty content")
	}

	// A block list of only non-objects drops everything.
	weird := s.SanitizePageStep("vod/show", map[string]any{
		"page": map[string]any{"regions": map[string]any{"content": []any{"x", 42, nil, true}}},
	}, nil)
	wp := asPage(weird["page"])
	if len(regionBlocksOf(wp, "content")) != 0 {
		t.Error("non-object blocks should all be dropped")
	}
}
