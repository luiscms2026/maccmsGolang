package novelhomegrid

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "novel_home_grid" {
		t.Fatalf("id = %q, want novel_home_grid", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if !m.PaletteInject {
		t.Fatal("palette_inject = false, want true")
	}
	if len(m.Props) != 6 {
		t.Fatalf("props len = %d, want 6", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Title != "猜你喜欢" || p.Subtitle != "为你精选好书" || p.Num != 9 || p.By != "hits_month" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 9, By: "bogus"}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
}

func TestResolveLang(t *testing.T) {
	if got := resolveTitleLang(Props{Title: "猜你喜欢"}); got != "vod_guess" {
		t.Fatalf("title lang = %q, want vod_guess", got)
	}
	if got := resolveSubtitleLang(Props{Subtitle: "为你精选好书"}); got != "novel_home_subtitle" {
		t.Fatalf("subtitle lang = %q, want novel_home_subtitle", got)
	}
	if got := firstClass("热血, 冒险"); got != "热血" {
		t.Fatalf("firstClass = %q, want 热血", got)
	}
}

func TestRenderGrid(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{
			{ArtID: 1, ArtName: "书名1", ArtPic: "/p/1.jpg", ArtAuthor: "作者甲"},
			{ArtID: 2, ArtName: "书名2", ArtRemarks: "更新至100章", ArtClass: "玄幻, 热血"},
		},
		Resolvers: &Resolvers{
			DetailURL: func(it Item) string { return "/art/" + strconv.Itoa(it.ArtID) },
			ImgURL:    func(p string) string { return "https://cdn" + p },
			ChapterRemarks: func(w io.Writer, remarks string) error {
				_, err := w.Write([]byte("<b>" + remarks + "</b>"))
				return err
			},
			LangKnown: func(text, key string) bool { return true },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="novel_home_grid"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "猜你喜欢") || !strings.Contains(out, `data-lang="vod_guess"`) {
		t.Fatalf("title missing: %s", out)
	}
	if !strings.Contains(out, "为你精选好书") {
		t.Fatalf("subtitle missing: %s", out)
	}
	if !strings.Contains(out, `id="nv-guess"`) {
		t.Fatalf("section id missing: %s", out)
	}
	if !strings.Contains(out, "书名1") || !strings.Contains(out, "作者甲") {
		t.Fatalf("card 1 missing: %s", out)
	}
	if !strings.Contains(out, "玄幻") {
		t.Fatalf("class meta missing: %s", out)
	}
	// card 2 has no pic → empty cover, and remarks badge.
	if !strings.Contains(out, "nv-book__img--empty") {
		t.Fatalf("empty cover missing: %s", out)
	}
	if !strings.Contains(out, "<b>更新至100章</b>") {
		t.Fatalf("remarks badge missing: %s", out)
	}
}

func TestRenderTitleArt(t *testing.T) {
	out := render(t, Config{
		Props: Props{Title: "猜你喜欢", TitleArt: true, Subtitle: "为你精选好书", Num: 9, By: "hits_month"},
		Items: []Item{{ArtID: 1, ArtName: "x"}},
		Resolvers: &Resolvers{
			ThemeAsset: func(p string) string { return "https://theme/" + p },
		},
	})
	if !strings.Contains(out, "nv-sec__title--wordmark") || !strings.Contains(out, `https://theme/img/banners/feed-title.webp`) {
		t.Fatalf("wordmark missing: %s", out)
	}
	if !strings.Contains(out, "is-sr-only") {
		t.Fatalf("sr-only title missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	if out := render(t, Config{Props: DefaultProps()}); out != "" {
		t.Fatalf("empty items must yield no output, got %q", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Items: []Item{{ArtID: 1, ArtName: `<script>alert(1)</script>`, ArtPic: "x"}},
		Resolvers: &Resolvers{
			DetailURL: func(it Item) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
