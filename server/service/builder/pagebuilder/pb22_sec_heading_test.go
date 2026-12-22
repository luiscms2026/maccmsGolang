package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB22 is the PB22 entry: it locks the sec_heading component wiring — the
// page-tree -> typed-props -> HTML chain through the secheading component —
// under stable sub-test names so `go test -run '^TestPB22$'` selects every case
// instead of matching zero tests.
func TestPB22(t *testing.T) {
	t.Run("scaffold_produces_sec_heading", testSecHeadingScaffold)
	t.Run("props_defaults", testSecHeadingDefaults)
	t.Run("props_title_unit_total", testSecHeadingText)
	t.Run("i18n_data_lang", testSecHeadingI18n)
	t.Run("total_block_suppression", testSecHeadingTotal)
	t.Run("escaping_title", testSecHeadingEscaping)
	t.Run("sanitizer_preserves", testSecHeadingSanitizerPreserves)
}

func renderSecHeadingBlock(t *testing.T, block map[string]any, rt SecHeadingRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderSecHeading(&buf, block, rt); err != nil {
		t.Fatalf("RenderSecHeading: %v", err)
	}
	return buf.String()
}

func testSecHeadingScaffold(t *testing.T) {
	page := NewScaffolder().DefaultPageForRoute("label/rank", "preset-clean")
	block := FindSecHeadingBlock(page)
	if block == nil {
		t.Fatal("label/rank scaffold has no sec_heading block")
	}
	out := renderSecHeadingBlock(t, block, SecHeadingRuntime{})
	if !strings.Contains(out, `class="pb-sec-heading"`) {
		t.Fatalf("scaffold render missing heading: %s", out)
	}
}

func testSecHeadingDefaults(t *testing.T) {
	out := renderSecHeadingBlock(t, map[string]any{"component": "sec_heading"}, SecHeadingRuntime{})
	if !strings.Contains(out, `class="pb-sec-heading"`) {
		t.Fatalf("defaults: missing heading: %s", out)
	}
	// no total -> no <small>.
	if strings.Contains(out, "<small>") {
		t.Fatal("defaults: must not render the total block")
	}
}

func testSecHeadingText(t *testing.T) {
	block := map[string]any{
		"component": "sec_heading",
		"props":     map[string]any{"title": "热门", "unit": "部", "total": "123"},
	}
	out := renderSecHeadingBlock(t, block, SecHeadingRuntime{})
	for _, want := range []string{"热门", "部", "123", "<small>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("text render missing %q\nfull: %s", want, out)
		}
	}
}

func testSecHeadingI18n(t *testing.T) {
	block := map[string]any{
		"component": "sec_heading",
		"props":     map[string]any{"title": "热门推荐", "title_lang": "string_sec_hot"},
	}
	out := renderSecHeadingBlock(t, block, SecHeadingRuntime{I18nKey: func(text, key string) string { return key }})
	if !strings.Contains(out, `data-lang="string_sec_hot"`) {
		t.Fatal("data-lang must be attached when i18n key known")
	}
	out = renderSecHeadingBlock(t, block, SecHeadingRuntime{})
	if strings.Contains(out, `data-lang=`) {
		t.Fatal("data-lang must not be attached without i18n resolver")
	}
}

func testSecHeadingTotal(t *testing.T) {
	// total empty/absent -> no small; total "0" -> small still renders.
	out := renderSecHeadingBlock(t, map[string]any{"component": "sec_heading", "props": map[string]any{"total": ""}}, SecHeadingRuntime{})
	if strings.Contains(out, "<small>") {
		t.Fatal("empty total must suppress the small block")
	}
	out = renderSecHeadingBlock(t, map[string]any{"component": "sec_heading", "props": map[string]any{"total": "0"}}, SecHeadingRuntime{})
	if !strings.Contains(out, "<small>0") {
		t.Fatal("total 0 must still render the small block")
	}
}

func testSecHeadingEscaping(t *testing.T) {
	block := map[string]any{
		"component": "sec_heading",
		"props":     map[string]any{"title": `<script>alert(1)</script>`},
	}
	out := renderSecHeadingBlock(t, block, SecHeadingRuntime{})
	if strings.Contains(out, `<script>`) {
		t.Fatal("title must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("title must render as escaped text")
	}
}

func testSecHeadingSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "sec_heading", "props": {"title": "标题", "unit": "条", "title_lang": ""}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "sec_heading")
	if b == nil {
		t.Fatal("sec_heading block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["title"] != "标题" || props["unit"] != "条" {
		t.Fatalf("sanitized props = %v, want title 标题 unit 条", props)
	}
}
