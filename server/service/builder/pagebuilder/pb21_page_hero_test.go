package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB21 is the PB21 entry: it locks the page_hero component wiring — the
// page-tree -> typed-props -> HTML chain through the pagehero component — under
// stable sub-test names so `go test -run '^TestPB21$'` selects every case
// instead of matching zero tests.
func TestPB21(t *testing.T) {
	t.Run("props_defaults_empty_header", testPageHeroDefaults)
	t.Run("props_kicker_title_desc", testPageHeroText)
	t.Run("actions_render", testPageHeroActions)
	t.Run("i18n_data_lang", testPageHeroI18n)
	t.Run("escaping_title_and_href", testPageHeroEscaping)
	t.Run("sanitizer_preserves", testPageHeroSanitizerPreserves)
}

func renderPageHeroBlock(t *testing.T, block map[string]any, rt PageHeroRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderPageHero(&buf, block, rt); err != nil {
		t.Fatalf("RenderPageHero: %v", err)
	}
	return buf.String()
}

func testPageHeroDefaults(t *testing.T) {
	// empty block -> just the header wrapper, no kicker/title/desc/actions.
	out := renderPageHeroBlock(t, map[string]any{"component": "page_hero"}, PageHeroRuntime{})
	if !strings.Contains(out, `<header class="pb-page-hero" data-component="page_hero">`) {
		t.Fatalf("defaults: missing header: %s", out)
	}
	for _, forbidden := range []string{"pb-page-hero__kicker", "pb-page-hero__title", "pb-page-hero__desc", "pb-page-hero__actions"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("defaults: must not render %s: %s", forbidden, out)
		}
	}
}

func testPageHeroText(t *testing.T) {
	block := map[string]any{
		"component": "page_hero",
		"props": map[string]any{
			"kicker": "推荐", "title": "重磅推荐", "desc": "精选内容",
			"title_id": "hero-title",
		},
	}
	out := renderPageHeroBlock(t, block, PageHeroRuntime{})
	for _, want := range []string{
		`class="pb-page-hero__kicker"`,
		`class="pb-page-hero__title"`,
		`class="pb-page-hero__desc"`,
		`id="hero-title"`,
		"推荐", "重磅推荐", "精选内容",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("text render missing %q\nfull: %s", want, out)
		}
	}
}

func testPageHeroActions(t *testing.T) {
	block := map[string]any{
		"component": "page_hero",
		"props": map[string]any{
			"actions": []any{
				map[string]any{"label": "立即播放", "href": "/play", "variant": "primary"},
				map[string]any{"label": "了解更多", "href": "/about", "variant": "ghost", "lang": "x", "rel": "nofollow"},
			},
		},
	}
	out := renderPageHeroBlock(t, block, PageHeroRuntime{})
	if !strings.Contains(out, `class="pb-page-hero__actions"`) {
		t.Fatal("actions row missing")
	}
	if !strings.Contains(out, `pb-page-hero__btn--ghost`) {
		t.Fatal("ghost variant missing modifier")
	}
	if !strings.Contains(out, `href="/play"`) || !strings.Contains(out, `href="/about"`) {
		t.Fatal("action hrefs missing")
	}
	if !strings.Contains(out, `rel="nofollow"`) {
		t.Fatal("action rel missing")
	}
}

func testPageHeroI18n(t *testing.T) {
	block := map[string]any{
		"component": "page_hero",
		"props":     map[string]any{"title": "热门推荐", "title_lang": "string_sec_hot"},
	}
	// I18nKey returns the key -> data-lang attached.
	out := renderPageHeroBlock(t, block, PageHeroRuntime{I18nKey: func(text, key string) string { return key }})
	if !strings.Contains(out, `data-lang="string_sec_hot"`) {
		t.Fatal("data-lang must be attached when i18n key known")
	}
	// nil I18nKey -> no data-lang.
	out = renderPageHeroBlock(t, block, PageHeroRuntime{})
	if strings.Contains(out, `data-lang=`) {
		t.Fatal("data-lang must not be attached without i18n resolver")
	}
}

func testPageHeroEscaping(t *testing.T) {
	block := map[string]any{
		"component": "page_hero",
		"props": map[string]any{
			"title": `<script>alert(1)</script>`,
			"actions": []any{
				map[string]any{"label": "x", "href": "javascript:alert(1)"},
			},
		},
	}
	out := renderPageHeroBlock(t, block, PageHeroRuntime{})
	if strings.Contains(out, `<script>`) {
		t.Fatal("title must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testPageHeroSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "page_hero", "props": {"title": "标题", "desc": "简介"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "page_hero")
	if b == nil {
		t.Fatal("page_hero block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["title"] != "标题" || props["desc"] != "简介" {
		t.Fatalf("sanitized props = %v, want title 标题 desc 简介", props)
	}
}
