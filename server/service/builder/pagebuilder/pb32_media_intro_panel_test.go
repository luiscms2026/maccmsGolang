package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	mediaintropanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-media_intro_panel-template-twig"
)

// TestPB32 is the PB32 entry: it locks the media_intro_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the mediaintropanel
// component — under stable sub-test names so `go test -run '^TestPB32$'`
// selects every case instead of matching zero tests.
func TestPB32(t *testing.T) {
	t.Run("props_defaults", testMediaIntroDefaults)
	t.Run("content_precedence", testMediaIntroPrecedence)
	t.Run("empty_content_renders_nothing", testMediaIntroEmpty)
	t.Run("i18n_data_lang", testMediaIntroI18n)
	t.Run("escaping_title", testMediaIntroEscaping)
	t.Run("sanitizer_preserves", testMediaIntroSanitizerPreserves)
}

func renderMediaIntroBlock(t *testing.T, block map[string]any, rt MediaIntroPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMediaIntroPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderMediaIntroPanel: %v", err)
	}
	return buf.String()
}

func testMediaIntroDefaults(t *testing.T) {
	rt := MediaIntroPanelRuntime{Subject: mediaintropanel.Subject{VodContent: "<p>内容</p>"}}
	out := renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, rt)
	if !strings.Contains(out, "剧情简介") {
		t.Fatal("default title 剧情简介 missing")
	}
	if !strings.Contains(out, `<p>内容</p>`) {
		t.Fatal("content must be emitted verbatim")
	}
}

func testMediaIntroPrecedence(t *testing.T) {
	// vod > art > manga.
	s := mediaintropanel.Subject{VodContent: "vod", ArtContent: "art", MangaContent: "manga"}
	out := renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, MediaIntroPanelRuntime{Subject: s})
	if !strings.Contains(out, "vod") || strings.Contains(out, "art") {
		t.Fatal("vod_content must win")
	}
	// art wins when vod empty.
	s.VodContent = ""
	out = renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, MediaIntroPanelRuntime{Subject: s})
	if !strings.Contains(out, "art") {
		t.Fatal("art_content must win when vod empty")
	}
	// manga wins when both empty.
	s.ArtContent = ""
	out = renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, MediaIntroPanelRuntime{Subject: s})
	if !strings.Contains(out, "manga") {
		t.Fatal("manga_content must win when vod/art empty")
	}
}

func testMediaIntroEmpty(t *testing.T) {
	if out := renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, MediaIntroPanelRuntime{}); out != "" {
		t.Fatalf("empty content must render nothing, got %q", out)
	}
}

func testMediaIntroI18n(t *testing.T) {
	rt := MediaIntroPanelRuntime{
		Subject:   mediaintropanel.Subject{VodContent: "x"},
		LangKnown: func(title, lang string) bool { return lang == "string_vod_synopsis" },
	}
	out := renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, rt)
	if !strings.Contains(out, `data-lang="string_vod_synopsis"`) {
		t.Fatal("data-lang must be attached when key known")
	}
	// nil LangKnown -> no data-lang.
	out = renderMediaIntroBlock(t, map[string]any{"component": "media_intro_panel"}, MediaIntroPanelRuntime{Subject: mediaintropanel.Subject{VodContent: "x"}})
	if strings.Contains(out, `data-lang=`) {
		t.Fatal("data-lang must not be attached without resolver")
	}
}

func testMediaIntroEscaping(t *testing.T) {
	rt := MediaIntroPanelRuntime{Subject: mediaintropanel.Subject{VodContent: "x"}}
	block := map[string]any{"component": "media_intro_panel", "props": map[string]any{"title": `<script>alert(1)</script>`}}
	out := renderMediaIntroBlock(t, block, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("title must be HTML-escaped")
	}
}

func testMediaIntroSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "media_intro_panel", "props": {"title": "剧情简介", "title_lang": "string_vod_synopsis"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "media_intro_panel")
	if b == nil {
		t.Fatal("media_intro_panel block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["title"] != "剧情简介" || props["title_lang"] != "string_vod_synopsis" {
		t.Fatalf("sanitized props = %v, want title 剧情简介 title_lang string_vod_synopsis", props)
	}
}
