package mangahomerow

import (
	"bytes"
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
	if m.ID != "manga_home_row" {
		t.Fatalf("id = %q, want manga_home_row", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if len(m.Props) != 4 {
		t.Fatalf("props len = %d, want 4", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.By != "hits" || p.Num != 10 {
		t.Fatalf("defaults = %+v, want by hits num 10", p)
	}
	if err := (Props{By: "hits", Num: 10}).Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := (Props{By: "bogus", Num: 10}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
	if err := (Props{By: "hits", Num: 2}).Validate(); err == nil {
		t.Fatal("validate num 2: want error")
	}
}

func TestResolveBy(t *testing.T) {
	if got := resolveBy(Props{By: "time"}); got != "time" {
		t.Fatalf("resolveBy explicit = %q, want time", got)
	}
	if got := resolveBy(Props{Preset: "buzz"}); got != "hits_week" {
		t.Fatalf("resolveBy preset buzz = %q, want hits_week", got)
	}
	if got := resolveBy(Props{}); got != "hits" {
		t.Fatalf("resolveBy empty = %q, want hits", got)
	}
}

func TestResolveTitleSubtitle(t *testing.T) {
	cfg := byConfigs[ByHitsWeek]
	// title override, subtitle not defined → cfg subtitle.
	if got := resolveSubtitle(Props{}, cfg); got != "恭喜你发现宝藏" {
		t.Fatalf("subtitle default = %q, want 恭喜你发现宝藏", got)
	}
	// explicit empty subtitle.
	if got := resolveSubtitle(Props{Subtitle: StrPtr("")}, cfg); got != "" {
		t.Fatalf("subtitle explicit empty = %q, want empty", got)
	}
}

func TestRenderCards(t *testing.T) {
	cfg := Config{
		Props: Props{By: "hits", Num: 10},
		Items: []MangaItem{{MangaID: 1, MangaName: "热血漫", MangaPic: "/p/1.jpg", MangaClass: "热血, 冒险", MangaHits: 99}},
		Resolvers: &Resolvers{
			DetailURL: func(it MangaItem) string { return "/manga/1" },
			ImgURL:    func(p string) string { return "https://cdn" + p },
			MoreHref:  func() string { return "/manga/show" },
			LangKnown: func(text, key string) bool { return true },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="manga_home_row"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "人气热门") || !strings.Contains(out, `data-lang="string_mc_hits_title"`) {
		t.Fatalf("title missing: %s", out)
	}
	if !strings.Contains(out, `id="mc-hits"`) {
		t.Fatalf("section id missing: %s", out)
	}
	if !strings.Contains(out, `href="/manga/1"`) || !strings.Contains(out, "热血漫") {
		t.Fatalf("card missing: %s", out)
	}
	if !strings.Contains(out, "热血 冒险") {
		t.Fatalf("class meta missing: %s", out)
	}
	if !strings.Contains(out, "mc-sec__more") || !strings.Contains(out, "更多") {
		t.Fatalf("more link missing: %s", out)
	}
}

func TestRenderHotMeta(t *testing.T) {
	out := render(t, Config{
		Props: Props{By: "hits_week", Num: 10},
		Items: []MangaItem{{MangaID: 1, MangaName: "x", MangaHitsWeek: 123, MangaClass: "热血"}},
	})
	if !strings.Contains(out, "mc-poster__meta--hot") {
		t.Fatalf("hot meta class missing: %s", out)
	}
	if !strings.Contains(out, "123") || !strings.Contains(out, "人热议中") {
		t.Fatalf("hot meta count missing: %s", out)
	}
}

func TestRenderRecentMeta(t *testing.T) {
	out := render(t, Config{
		Props: Props{By: "time", Num: 10},
		Items: []MangaItem{{MangaID: 1, MangaName: "x", MangaRemarks: "", MangaClass: "热血"}},
	})
	if !strings.Contains(out, "更新中") {
		t.Fatalf("recent fallback 更新中 missing: %s", out)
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
		Items: []MangaItem{{MangaID: 1, MangaName: `<script>alert(1)</script>`, MangaPic: `"><script>`}},
		Resolvers: &Resolvers{
			DetailURL: func(it MangaItem) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("values must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
