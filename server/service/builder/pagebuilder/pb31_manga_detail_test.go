package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	mangadetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-manga_detail-template-twig"
)

// TestPB31 is the PB31 entry: it locks the manga_detail component wiring — the
// page-tree -> typed-props -> HTML chain through the mangadetail component —
// under stable sub-test names so `go test -run '^TestPB31$'` selects every case
// instead of matching zero tests.
func TestPB31(t *testing.T) {
	t.Run("props_defaults", testMangaDetailDefaults)
	t.Run("manga_zero_renders_nothing", testMangaDetailZero)
	t.Run("render_hero", testMangaDetailHero)
	t.Run("show_chapters_false", testMangaDetailToggle)
	t.Run("illegal_card_rejected", testMangaDetailIllegal)
	t.Run("escaping_name", testMangaDetailEscaping)
	t.Run("sanitizer_preserves", testMangaDetailSanitizerPreserves)
}

func renderMangaDetailBlock(t *testing.T, block map[string]any, rt MangaDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMangaDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderMangaDetail: %v", err)
	}
	return buf.String()
}

func mangaDetailManga() mangadetail.Manga {
	return mangadetail.Manga{
		ID:       3,
		Name:     "示例漫画",
		Pic:      "cover.jpg",
		Blurb:    "简介",
		Hits:     200,
		TypeName: "热血",
		PageList: []mangadetail.Group{{SID: 1, FromName: "来源A", Episodes: []mangadetail.Episode{{NID: 1, Name: "第1话"}}}},
	}
}

func testMangaDetailDefaults(t *testing.T) {
	rt := MangaDetailRuntime{Manga: mangaDetailManga()}
	out := renderMangaDetailBlock(t, map[string]any{"component": "manga_detail"}, rt)
	if !strings.Contains(out, `data-component="manga_detail"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testMangaDetailZero(t *testing.T) {
	rt := MangaDetailRuntime{Manga: mangadetail.Manga{ID: 0}}
	if out := renderMangaDetailBlock(t, map[string]any{"component": "manga_detail"}, rt); out != "" {
		t.Fatalf("manga id 0 must render nothing, got %q", out)
	}
}

func testMangaDetailHero(t *testing.T) {
	rt := MangaDetailRuntime{Manga: mangaDetailManga()}
	out := renderMangaDetailBlock(t, map[string]any{"component": "manga_detail"}, rt)
	for _, want := range []string{
		"示例漫画",
		"热血",
		`data-component="manga_detail"`,
		`data-mac-manga-id="3"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("hero missing %q\nfull: %s", want, out)
		}
	}
}

func testMangaDetailToggle(t *testing.T) {
	rt := MangaDetailRuntime{Manga: mangaDetailManga()}
	block := map[string]any{"component": "manga_detail", "props": map[string]any{"show_chapters": false}}
	out := renderMangaDetailBlock(t, block, rt)
	if strings.Contains(out, `id="media-eps"`) {
		t.Fatal("show_chapters=false must hide the chapters panel")
	}
}

func testMangaDetailIllegal(t *testing.T) {
	block := map[string]any{"component": "manga_detail", "props": map[string]any{"card": "hero"}}
	var buf bytes.Buffer
	if err := RenderMangaDetail(&buf, block, MangaDetailRuntime{Manga: mangaDetailManga()}); err == nil {
		t.Fatal("unknown card must error")
	}
	if buf.Len() != 0 {
		t.Fatalf("unknown card wrote output before error: %q", buf.String())
	}
}

func testMangaDetailEscaping(t *testing.T) {
	manga := mangaDetailManga()
	manga.Name = `<script>alert(1)</script>`
	rt := MangaDetailRuntime{Manga: manga}
	out := renderMangaDetailBlock(t, map[string]any{"component": "manga_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("manga name must be HTML-escaped")
	}
}

func testMangaDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "manga/detail",
		"regions": {
			"content": [{"component": "manga_detail", "props": {"show_chapters": true, "show_intro": true, "card": "poster-v", "ratio": "3-4"}}]
		}
	}`)
	out := s.SanitizePbPage("manga/detail", page)
	b := blockByComponent(asPage(out), "content", "manga_detail")
	if b == nil {
		t.Fatal("manga_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_chapters"] != true || props["card"] != "poster-v" {
		t.Fatalf("sanitized props = %v, want show_chapters true card poster-v", props)
	}
}
