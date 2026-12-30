package novelhomerow

import (
	"bytes"
	"io"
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
	if m.ID != "novel_home_row" {
		t.Fatalf("id = %q, want novel_home_row", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if !m.PaletteInject {
		t.Fatal("palette_inject = false, want true")
	}
	if len(m.Props) != 4 {
		t.Fatalf("props len = %d, want 4", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Preset != "hot" || p.Num != 12 {
		t.Fatalf("defaults = %+v, want preset hot num 12", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Preset: "bogus", Num: 12}).Validate(); err == nil {
		t.Fatal("validate bogus preset: want error")
	}
}

func TestResolve(t *testing.T) {
	cfg := presetConfigs[PresetFinish]
	if got := resolveTitle(Props{}, cfg); got != "完本好书" {
		t.Fatalf("title = %q, want 完本好书", got)
	}
	if got := resolveSubtitle(Props{}, cfg); got != "一口气追到大结局" {
		t.Fatalf("subtitle = %q, want 一口气追到大结局", got)
	}
	if got := resolveSubtitle(Props{Subtitle: StrPtr("")}, cfg); got != "" {
		t.Fatalf("subtitle explicit empty = %q, want empty", got)
	}
	if got := resolveSectionID(Props{}, cfg); got != "nv-finish" {
		t.Fatalf("section id = %q, want nv-finish", got)
	}
}

func TestRenderRow(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{
			{ArtID: 1, ArtName: "书名1", ArtPic: "/p/1.jpg", ArtAuthor: "作者甲"},
			{ArtID: 2, ArtName: "书名2", ArtRemarks: "更新至100章", ArtClass: "玄幻"},
		},
		Resolvers: &Resolvers{
			DetailURL: func(it Item) string { return "/art/1" },
			ImgURL:    func(p string) string { return "https://cdn" + p },
			ChapterRemarks: func(w io.Writer, remarks string) error {
				_, err := w.Write([]byte("<b>" + remarks + "</b>"))
				return err
			},
			MoreBase:  func() string { return "/art/show" },
			LangKnown: func(text, key string) bool { return true },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="novel_home_row"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "pb-novel-home-row--hot") {
		t.Fatalf("preset modifier missing: %s", out)
	}
	if !strings.Contains(out, "人气推荐") || !strings.Contains(out, `data-lang="string_nv_hot_title"`) {
		t.Fatalf("title missing: %s", out)
	}
	if !strings.Contains(out, `id="nv-hot"`) {
		t.Fatalf("section id missing: %s", out)
	}
	if !strings.Contains(out, "书名1") || !strings.Contains(out, "作者甲") {
		t.Fatalf("card 1 missing: %s", out)
	}
	if !strings.Contains(out, "<b>更新至100章</b>") {
		t.Fatalf("remarks badge missing: %s", out)
	}
	if !strings.Contains(out, `href="/art/show?by=hits"`) {
		t.Fatalf("more href missing: %s", out)
	}
}

func TestRenderFinishSubtitle(t *testing.T) {
	out := render(t, Config{
		Props: Props{Preset: "finish", Num: 12},
		Items: []Item{{ArtID: 1, ArtName: "x"}},
		Resolvers: &Resolvers{
			LangKnown: func(text, key string) bool { return true },
		},
	})
	if !strings.Contains(out, "完本好书") || !strings.Contains(out, "一口气追到大结局") {
		t.Fatalf("finish header missing: %s", out)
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
