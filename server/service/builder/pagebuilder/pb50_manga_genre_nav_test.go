package pagebuilder

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	mangagenrenav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-manga_genre_nav-template-twig"
)

// TestPB50 is the PB50 entry: it locks the manga_genre_nav component wiring —
// the page-tree -> typed-props -> HTML chain through the mangagenrenav
// component — under stable sub-test names so `go test -run '^TestPB50$'`
// selects every case instead of matching zero tests.
func TestPB50(t *testing.T) {
	t.Run("props_defaults", testMangaGenreNavProps)
	t.Run("render_pills", testMangaGenreNavRender)
	t.Run("empty_no_output", testMangaGenreNavEmpty)
	t.Run("sanitizer_preserves", testMangaGenreNavSanitizerPreserves)
}

func renderMangaGenreNavBlock(t *testing.T, block map[string]any, rt MangaGenreNavRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMangaGenreNav(&buf, block, rt); err != nil {
		t.Fatalf("RenderMangaGenreNav: %v", err)
	}
	return buf.String()
}

func testMangaGenreNavProps(t *testing.T) {
	block := map[string]any{"component": "manga_genre_nav", "props": map[string]any{"num": 20, "more_url": "manga/type"}}
	p := MangaGenreNavProps(block)
	if p.Num != 20 || p.MoreURL != "manga/type" {
		t.Fatalf("props = %+v, want num 20 more_url manga/type", p)
	}
	// absent props -> defaults (num 16, more_url manga/show).
	if p := MangaGenreNavProps(map[string]any{"component": "manga_genre_nav"}); p.Num != 16 || p.MoreURL != "manga/show" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testMangaGenreNavRender(t *testing.T) {
	rt := MangaGenreNavRuntime{
		Items:   []mangagenrenav.TypeItem{{TypeID: 1, TypeName: "热血"}, {TypeID: 2, TypeName: "恋爱"}},
		TypeURL: func(t mangagenrenav.TypeItem) string { return "/manga/type/" + strconv.Itoa(t.TypeID) },
		AllURL:  func() string { return "/manga/show" },
	}
	block := map[string]any{"component": "manga_genre_nav", "props": map[string]any{"num": 16}}
	out := renderMangaGenreNavBlock(t, block, rt)
	if !strings.Contains(out, `data-component="manga_genre_nav"`) || !strings.Contains(out, "热血") || !strings.Contains(out, "恋爱") {
		t.Fatalf("pills missing: %s", out)
	}
	if !strings.Contains(out, `mc-genre__pill--more`) || !strings.Contains(out, "全部") {
		t.Fatalf("more pill missing: %s", out)
	}
}

func testMangaGenreNavEmpty(t *testing.T) {
	out := renderMangaGenreNavBlock(t, map[string]any{"component": "manga_genre_nav"}, MangaGenreNavRuntime{})
	if out != "" {
		t.Fatalf("empty genres must yield no output, got %q", out)
	}
}

func testMangaGenreNavSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "manga/index",
		"regions": {
			"hero": [{"component": "manga_genre_nav", "props": {"num": 16, "more_url": "manga/show"}}]
		}
	}`)
	out := s.SanitizePbPage("manga/index", page)
	b := blockByComponent(asPage(out), "hero", "manga_genre_nav")
	if b == nil {
		t.Fatal("manga_genre_nav block dropped from hero")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 16 || props["more_url"] != "manga/show" {
		t.Fatalf("sanitized props = %v, want num 16 more_url manga/show", props)
	}
}
