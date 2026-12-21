package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
)

// TestPB01 is the PB01 entry: it locks the channel_strip component wiring —
// the preset/page-tree -> typed-props -> HTML chain through the channelstrip
// component, plus the nine-icon catalog — under stable sub-test names so
// `go test -run '^TestPB01$'` selects every case instead of matching zero.
func TestPB01(t *testing.T) {
	t.Run("preset_seed_renders_channel_nav", testPresetSeedRendersNav)
	t.Run("props_defaults_match_component_json", testPropsDefaults)
	t.Run("props_explicit_false_hides_icons", testPropsExplicitFalse)
	t.Run("runtime_routes_and_chips", testRuntimeRoutesAndChips)
	t.Run("icon_catalog_all_nine_wired", testIconCatalog)
	t.Run("render_references_all_icons", testRenderReferencesIcons)
	t.Run("illegal_props_rejected", testIllegalPropsRejected)
	t.Run("escaping_chip_name_and_url", testEscaping)
	t.Run("page_without_strip_is_noop", testPageWithoutStrip)
	t.Run("runtime_registry_registers_channel_strip", testRuntimeRegistry)
	t.Run("render_channel_region_dispatches_registered_blocks", testRenderChannelRegion)
	t.Run("disabled_channel_strip_skipped", testDisabledChannelStripSkipped)
}

// renderBlock is a test helper: render a channel_strip block with rt.
func renderBlock(t *testing.T, block map[string]any, rt ChannelStripRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderChannelStrip(&buf, block, rt); err != nil {
		t.Fatalf("RenderChannelStrip: %v", err)
	}
	return buf.String()
}

// runtimeWithChips returns a runtime whose top types produce three chips and a
// concrete path_tpl, so icon <img> srcs are assertable.
func runtimeWithChips() ChannelStripRuntime {
	return ChannelStripRuntime{
		Context: channelstrip.Context{Path: "/", PathTpl: "/theme/"},
		TopTypes: []channelstrip.TypeRow{
			{TypeID: 1, TypeName: "电影", URL: "/type/1"},
			{TypeID: 2, TypeName: "电视剧", URL: "/type/2"},
			{TypeID: 3, TypeName: "动漫", URL: "/type/3"},
		},
	}
}

func testPresetSeedRendersNav(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindChannelStripBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no channel_strip block in channel region")
	}

	out := renderBlock(t, block, runtimeWithChips())
	for _, want := range []string{
		`<nav class="bili-channel" aria-label="频道"`,
		`data-channel-nav`,
		`class="bili-channel__desk"`,
		`class="bili-channel__mob"`,
		`class="bili-channel__icons"`,
		`href="/type/1"`, // top-types chip link
		`data-lang="string_gbook"`,
		`data-lang="string_map"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset seed render missing %q", want)
		}
	}
	// seed props: compact false, so no compact modifier.
	if strings.Contains(out, "bili-channel--compact") {
		t.Fatalf("preset-clean seed must render non-compact nav")
	}
	// seed show_live=false: no 直播 link.
	if strings.Contains(out, `data-lang="string_live"`) {
		t.Fatalf("preset-clean seed (show_live=false) must not render 直播")
	}

	// the full page-tree entry renders the same block.
	var buf bytes.Buffer
	found, err := RenderChannelStripPage(&buf, seed, runtimeWithChips())
	if err != nil || !found {
		t.Fatalf("RenderChannelStripPage = (%v, %v), want (true, nil)", found, err)
	}
	if buf.String() != out {
		t.Fatalf("RenderChannelStripPage output differs from RenderChannelStrip")
	}
}

func testPropsDefaults(t *testing.T) {
	// An empty block (no props) must fall back to the component.json defaults:
	// icons on, more on, live off, gbook/map on, compact off, chip_limit 11.
	out := renderBlock(t, map[string]any{"component": "channel_strip"}, runtimeWithChips())
	if !strings.Contains(out, `class="bili-channel__icons"`) {
		t.Fatal("defaults: icons row missing (show_icons default true)")
	}
	if !strings.Contains(out, `data-lang="string_gbook"`) {
		t.Fatal("defaults: gbook more link missing (show_gbook default true)")
	}
	if strings.Contains(out, `data-lang="string_live"`) {
		t.Fatal("defaults: live link present (show_live default false)")
	}
	if strings.Contains(out, "bili-channel--compact") {
		t.Fatal("defaults: compact modifier present (default false)")
	}
}

func testPropsExplicitFalse(t *testing.T) {
	block := map[string]any{
		"component": "channel_strip",
		"props":     map[string]any{"show_icons": false, "show_gbook": false},
	}
	out := renderBlock(t, block, runtimeWithChips())
	if strings.Contains(out, `class="bili-channel__icons"`) {
		t.Fatal("show_icons=false must hide the desktop icon row")
	}
	if strings.Contains(out, `data-lang="string_gbook"`) {
		t.Fatal("show_gbook=false must hide the 留言 more link")
	}
	// show_more stays at its default (true), so the more row still exists for map.
	if !strings.Contains(out, `data-lang="string_map"`) {
		t.Fatal("show_map default true must still render the 地图 link")
	}
}

func testRuntimeRoutesAndChips(t *testing.T) {
	rt := ChannelStripRuntime{
		Context: channelstrip.Context{Path: "/", PathTpl: "/theme/"},
		Routes: channelstrip.Routes{
			VodLast:    "/vod/last",
			RankIndex:  "/label/rank",
			MangaIndex: "/manga",
			ArtIndex:   "/art",
			TopicIndex: "/topic",
			LiveShow:   "/live",
			GbookIndex: "/gbook",
			MapIndex:   "/map",
		},
		TopTypes: []channelstrip.TypeRow{{TypeID: 5, TypeName: "电影", URL: "/type/5"}},
	}
	block := map[string]any{"component": "channel_strip", "props": map[string]any{"show_live": true}}
	out := renderBlock(t, block, rt)

	// fixed desktop icon links use the runtime routes.
	for _, want := range []string{
		`href="/vod/last"`,
		`href="/label/rank"`,
		`href="/manga"`,
		`href="/art"`,
		`href="/topic"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("routes: missing %q", want)
		}
	}
	// runtime chip link present.
	if !strings.Contains(out, `href="/type/5"`) {
		t.Fatal("routes: missing runtime chip link")
	}
	// show_live=true renders the live link with the runtime route.
	if !strings.Contains(out, `href="/live"`) || !strings.Contains(out, `data-lang="string_live"`) {
		t.Fatal("show_live=true must render 直播 with the runtime live route")
	}
}

func testIconCatalog(t *testing.T) {
	icons := ChannelStripIcons()
	if len(icons) != 11 {
		t.Fatalf("icon catalog size = %d, want 11", len(icons))
	}
	wantOrder := []string{
		"channel-hot", "channel-rank", "channel-manga", "channel-art", "channel-topic",
		"channel-live", "channel-gbook", "channel-map", "chevron-down",
		"channel-actor", "channel-role",
	}
	for i, want := range wantOrder {
		if icons[i].Name != want {
			t.Fatalf("icon[%d].Name = %q, want %q", i, icons[i].Name, want)
		}
		if icons[i].Component != "channel_strip" {
			t.Fatalf("icon %q Component = %q, want channel_strip", want, icons[i].Component)
		}
		if icons[i].Mode != "inline" {
			t.Fatalf("icon %q Mode = %q, want inline", want, icons[i].Mode)
		}
		if icons[i].Render == nil {
			t.Fatalf("icon %q has nil Render", want)
		}
	}

	// every icon renders a non-empty 24x24 svg fragment.
	for _, ic := range icons {
		var buf bytes.Buffer
		if err := ic.Render(&buf); err != nil {
			t.Fatalf("icon %q Render: %v", ic.Name, err)
		}
		out := buf.String()
		if !strings.Contains(out, `<svg`) || !strings.Contains(out, `viewBox="0 0 24 24"`) {
			t.Fatalf("icon %q render is not a valid svg fragment: %q", ic.Name, out)
		}
	}

	// RenderChannelStripIcon: known name works, unknown name errors.
	var buf bytes.Buffer
	if err := RenderChannelStripIcon(&buf, "chevron-down"); err != nil {
		t.Fatalf("RenderChannelStripIcon(chevron-down): %v", err)
	}
	if buf.Len() == 0 {
		t.Fatal("RenderChannelStripIcon(chevron-down) wrote nothing")
	}
	if err := RenderChannelStripIcon(&bytes.Buffer{}, "nope"); err == nil {
		t.Fatal("RenderChannelStripIcon(unknown) must error")
	}
}

func testRenderReferencesIcons(t *testing.T) {
	// show_live defaults to false, so enable it to exercise all four inline
	// fragments (live/gbook/map/chevron-down) in one render.
	out := renderBlock(t, map[string]any{"component": "channel_strip", "props": map[string]any{"show_live": true}}, runtimeWithChips())

	// five img-mode desktop icons point at the theme asset base + .svg file.
	for _, name := range []string{"channel-hot", "channel-rank", "channel-manga", "channel-art", "channel-topic"} {
		want := `src="/theme/page-builder-components/channel_strip/icons/` + name + `.svg"`
		if !strings.Contains(out, want) {
			t.Fatalf("render missing img icon src %q", want)
		}
	}
	// four inline-mode fragments are inlined with their ts-icon classes.
	for _, want := range []string{
		"ts-icon--channel-live",
		"ts-icon--channel-gbook",
		"ts-icon--channel-map",
		"ts-icon--chevron-down",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing inline icon class %q", want)
		}
	}
}

func testIllegalPropsRejected(t *testing.T) {
	rt := runtimeWithChips()
	cases := []map[string]any{
		{"chip_limit": 2},       // below min 3
		{"chip_limit": 21},      // above max 20
		{"chip_limit": -1},      // negative
		{"type_ids": []any{0}},  // non-positive
		{"type_ids": []any{-3}}, // non-positive
		{"type_ids": "1,2"},     // wrong shape
	}
	for _, props := range cases {
		block := map[string]any{"component": "channel_strip", "props": props}
		var buf bytes.Buffer
		if err := RenderChannelStrip(&buf, block, rt); err == nil {
			t.Fatalf("RenderChannelStrip(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderChannelStrip(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}

	// legal props still render (sanity: the rejection is input-specific).
	ok := map[string]any{"component": "channel_strip", "props": map[string]any{"chip_limit": 5, "type_ids": []any{1}}}
	_ = renderBlock(t, ok, rt)
}

func testEscaping(t *testing.T) {
	rt := runtimeWithChips()
	rt.TopTypes = []channelstrip.TypeRow{
		{TypeID: 1, TypeName: `<script>alert(1)</script>`, URL: `/type/1`},
		{TypeID: 2, TypeName: "ok", URL: `javascript:alert(1)`},
	}
	out := renderBlock(t, map[string]any{"component": "channel_strip"}, rt)
	if strings.Contains(out, "<script>") {
		t.Fatal("chip name must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("chip name must render as escaped text")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testPageWithoutStrip(t *testing.T) {
	// np2 homepage has an empty channel region: no channel_strip block.
	np2, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 seed missing")
	}
	if FindChannelStripBlock(np2) != nil {
		t.Fatal("preset-np2 seed must have no channel_strip block")
	}
	var buf bytes.Buffer
	found, err := RenderChannelStripPage(&buf, np2, runtimeWithChips())
	if err != nil {
		t.Fatalf("RenderChannelStripPage(np2) = error %v", err)
	}
	if found {
		t.Fatal("RenderChannelStripPage(np2) must report found=false")
	}
	if buf.Len() != 0 {
		t.Fatalf("RenderChannelStripPage(np2) wrote %d bytes, want 0", buf.Len())
	}
}

// testRuntimeRegistry locks the runtime component registration: channel_strip
// is the registered renderer and RenderBlock dispatches through it, while an
// unregistered component is rejected at the render boundary.
func testRuntimeRegistry(t *testing.T) {
	comps := RegisteredComponents()
	if len(comps) != 1 || comps[0] != "channel_strip" {
		t.Fatalf("RegisteredComponents() = %v, want [channel_strip]", comps)
	}
	if !IsRegisteredComponent("channel_strip") {
		t.Fatal("channel_strip must be registered")
	}
	if IsRegisteredComponent("theme_ads") {
		t.Fatal("theme_ads must not be registered in this runtime")
	}

	// RenderBlock dispatches the registered channel_strip renderer.
	block := map[string]any{"component": "channel_strip", "props": map[string]any{"chip_limit": 5}}
	var buf bytes.Buffer
	if err := RenderBlock(&buf, block, runtimeWithChips()); err != nil {
		t.Fatalf("RenderBlock(channel_strip): %v", err)
	}
	if !strings.Contains(buf.String(), `data-channel-nav`) {
		t.Fatal("RenderBlock(channel_strip) did not render the nav")
	}

	// an unregistered component is an error, with no partial output.
	var bad bytes.Buffer
	if err := RenderBlock(&bad, map[string]any{"component": "theme_ads"}, runtimeWithChips()); err == nil {
		t.Fatal("RenderBlock(theme_ads) must error: no registered renderer")
	}
	if bad.Len() != 0 {
		t.Fatalf("RenderBlock(theme_ads) wrote %d bytes before erroring", bad.Len())
	}
	if err := RenderBlock(&bad, map[string]any{}, runtimeWithChips()); err == nil {
		t.Fatal("RenderBlock(empty block) must error: no component id")
	}
}

// testRenderChannelRegion renders a preset channel region through the runtime
// registry: the channel_strip block is dispatched and the theme_ads ad blocks
// are skipped (not errors), so the region renders exactly one nav.
func testRenderChannelRegion(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean seed missing")
	}
	var buf bytes.Buffer
	n, err := RenderChannelRegion(&buf, seed, runtimeWithChips())
	if err != nil {
		t.Fatalf("RenderChannelRegion: %v", err)
	}
	if n != 1 {
		t.Fatalf("RenderChannelRegion rendered %d blocks, want 1 (only channel_strip registered)", n)
	}
	out := buf.String()
	if !strings.Contains(out, `data-channel-nav`) {
		t.Fatal("RenderChannelRegion output missing the channel nav")
	}
	if strings.Contains(out, `bili-channel__ad`) {
		t.Fatal("RenderChannelRegion must not render unregistered ad blocks")
	}

	// np2 (no channel_strip) renders zero registered blocks, no error.
	var np2Buf bytes.Buffer
	np2, _ := HomepageSeed("preset-np2")
	n, err = RenderChannelRegion(&np2Buf, np2, runtimeWithChips())
	if err != nil {
		t.Fatalf("RenderChannelRegion(np2): %v", err)
	}
	if n != 0 || np2Buf.Len() != 0 {
		t.Fatalf("RenderChannelRegion(np2) = (%d, %d bytes), want (0, 0)", n, np2Buf.Len())
	}
}

// testDisabledChannelStripSkipped locks the v11 disabled-block skip: a
// channel_strip block with enabled=false is not found/rendered (the designer's
// disabled nav must not reappear on the published page).
func testDisabledChannelStripSkipped(t *testing.T) {
	page := map[string]any{
		"regions": map[string]any{
			"channel": []any{
				map[string]any{"component": "channel_strip", "enabled": false, "props": map[string]any{"compact": true}},
			},
		},
	}
	if FindChannelStripBlock(page) != nil {
		t.Fatal("disabled channel_strip block must not be found")
	}
	var buf bytes.Buffer
	n, err := RenderChannelRegion(&buf, page, runtimeWithChips())
	if err != nil {
		t.Fatalf("RenderChannelRegion: %v", err)
	}
	if n != 0 || buf.Len() != 0 {
		t.Fatalf("disabled channel_strip rendered %d blocks / %d bytes, want 0/0", n, buf.Len())
	}
	// the same block with enabled=true renders.
	page["regions"].(map[string]any)["channel"] = []any{
		map[string]any{"component": "channel_strip", "enabled": true, "props": map[string]any{"compact": true}},
	}
	if FindChannelStripBlock(page) == nil {
		t.Fatal("enabled channel_strip block must be found")
	}
}
