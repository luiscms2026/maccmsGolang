package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	section "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-section-template-twig"
)

// TestPB13 is the PB13 entry: it locks the section component wiring — the
// page-tree -> typed-props -> HTML chain through the section component — under
// stable sub-test names so `go test -run '^TestPB13$'` selects every case
// instead of matching zero tests.
func TestPB13(t *testing.T) {
	t.Run("preset_seed_renders_section", testSectionPresetSeed)
	t.Run("props_defaults_no_head", testSectionDefaults)
	t.Run("props_title_icon_card", testSectionTitleIconCard)
	t.Run("body_children_render", testSectionBody)
	t.Run("more_url_and_show_more", testSectionMore)
	t.Run("head_sort_builds_sort_nav", testSectionHeadSort)
	t.Run("illegal_enum_rejected", testSectionIllegalEnum)
	t.Run("escaping_title", testSectionEscaping)
	t.Run("sanitizer_preserves_section", testSectionSanitizerPreserves)
}

func sectionChildRenderer(t *testing.T) func(w io.Writer, child section.Block, path string) error {
	return func(w io.Writer, child section.Block, path string) error {
		t.Helper()
		_, err := io.WriteString(w, child["component"].(string))
		return err
	}
}

func renderSectionBlock(t *testing.T, block map[string]any, rt SectionRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderSection(&buf, block, rt); err != nil {
		t.Fatalf("RenderSection: %v", err)
	}
	return buf.String()
}

func testSectionPresetSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindSectionBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no section block")
	}
	out := renderSectionBlock(t, block, SectionRuntime{})
	if !strings.Contains(out, `<section class="bili-sec"`) {
		t.Fatalf("seed section render missing wrapper: %s", out)
	}
	if !strings.Contains(out, `class="bili-sec__body"`) {
		t.Fatalf("seed section render missing body: %s", out)
	}
}

func testSectionDefaults(t *testing.T) {
	// empty block: no title, no icon -> no head.
	out := renderSectionBlock(t, map[string]any{"component": "section"}, SectionRuntime{})
	if !strings.Contains(out, `class="bili-sec"`) {
		t.Fatalf("defaults: missing wrapper: %s", out)
	}
	if strings.Contains(out, `bili-sec__head`) {
		t.Fatal("defaults: empty title + no icon must not render the head")
	}
	if strings.Contains(out, "bili-sec--card") {
		t.Fatal("defaults: must not carry the card modifier")
	}
}

func testSectionTitleIconCard(t *testing.T) {
	block := map[string]any{
		"component": "section",
		"props":     map[string]any{"title": "热门推荐", "icon": "fire", "variant": "card"},
	}
	out := renderSectionBlock(t, block, SectionRuntime{})
	if !strings.Contains(out, `bili-sec bili-sec--card`) {
		t.Fatal("card variant missing modifier")
	}
	if !strings.Contains(out, `class="bili-sec__head"`) {
		t.Fatal("title+icon must render the head")
	}
	if !strings.Contains(out, "热门推荐") {
		t.Fatal("title missing from head")
	}
	// fire icon maps to the star glyph (img mode).
	if !strings.Contains(out, `ts-icon--star`) || !strings.Contains(out, `icons/star.svg`) {
		t.Fatal("fire icon must map to star.svg in img mode")
	}
}

func testSectionBody(t *testing.T) {
	block := map[string]any{
		"component": "section",
		"slots": map[string]any{
			"body": []any{
				map[string]any{"component": "vod_list"},
				map[string]any{"component": "rank_list"},
			},
		},
	}
	rt := SectionRuntime{Resolvers: &section.Resolvers{RenderChild: sectionChildRenderer(t)}}
	out := renderSectionBlock(t, block, rt)
	if !strings.Contains(out, "vod_list") || !strings.Contains(out, "rank_list") {
		t.Fatalf("body children missing: %s", out)
	}
	if strings.Index(out, "vod_list") > strings.Index(out, "rank_list") {
		t.Fatal("body children must render in slot order")
	}
}

func testSectionMore(t *testing.T) {
	block := map[string]any{
		"component": "section",
		"props":     map[string]any{"title": "最新更新", "more_url": "vod/index"},
	}
	rt := SectionRuntime{Resolvers: &section.Resolvers{URL: func(route string, params section.URLParams) string { return "/" + route }}}
	out := renderSectionBlock(t, block, rt)
	if !strings.Contains(out, `href="/vod/index"`) {
		t.Fatalf("more link missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="string_more"`) {
		t.Fatal("more link missing the 更多 label")
	}

	// explicit show_more=false hides the more link.
	block["props"] = map[string]any{"title": "最新更新", "more_url": "vod/index", "show_more": false}
	out = renderSectionBlock(t, block, rt)
	if strings.Contains(out, `class="more"`) {
		t.Fatal("show_more=false must hide the more link")
	}
}

func testSectionHeadSort(t *testing.T) {
	block := map[string]any{
		"component": "section",
		"props":     map[string]any{"title": "筛选", "head_sort": "vod_show", "sort_route": "show"},
	}
	rt := SectionRuntime{
		Resolvers: &section.Resolvers{
			URL:     func(route string, params section.URLParams) string { return "/" + route },
			TypeURL: func(t section.TypeInfo, params section.URLParams, route string) string { return "/type/1" },
		},
	}
	out := renderSectionBlock(t, block, rt)
	if !strings.Contains(out, `class="bili-sec__sort"`) {
		t.Fatalf("head_sort must render the sort nav: %s", out)
	}
	// vod_show -> 周热度/月热度/总热度 sort links.
	for _, want := range []string{"周热度", "月热度", "总热度"} {
		if !strings.Contains(out, want) {
			t.Fatalf("sort nav missing %q: %s", want, out)
		}
	}
}

func testSectionIllegalEnum(t *testing.T) {
	cases := []map[string]any{
		{"variant": "hero"},
		{"icon": "nope"},
		{"title_mode": "banana"},
		{"head_sort": "bad"},
	}
	for _, props := range cases {
		block := map[string]any{"component": "section", "props": props}
		var buf bytes.Buffer
		if err := RenderSection(&buf, block, SectionRuntime{}); err == nil {
			t.Fatalf("RenderSection(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderSection(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}
	// empty enum values are valid (unset).
	_ = renderSectionBlock(t, map[string]any{"component": "section", "props": map[string]any{"icon": "", "variant": ""}}, SectionRuntime{})
}

func testSectionEscaping(t *testing.T) {
	block := map[string]any{
		"component": "section",
		"props":     map[string]any{"title": `<script>alert(1)</script>`},
	}
	out := renderSectionBlock(t, block, SectionRuntime{})
	if strings.Contains(out, "<script>") {
		t.Fatal("title must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("title must render as escaped text")
	}
}

func testSectionSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "section", "props": {"title": "热门", "variant": "plain"}, "slots": {"body": [{"component": "vod_list"}]}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	blocks := regionBlocksOf(asPage(out), "content")
	if len(blocks) != 1 {
		t.Fatalf("content blocks = %d, want 1 (section preserved)", len(blocks))
	}
	b, _ := blocks[0].(map[string]any)
	if b["component"] != "section" {
		t.Fatalf("component = %v, want section", b["component"])
	}
	props, _ := b["props"].(map[string]any)
	if props["title"] != "热门" || props["variant"] != "plain" {
		t.Fatalf("sanitized props = %v, want title 热门 variant plain", props)
	}
}
