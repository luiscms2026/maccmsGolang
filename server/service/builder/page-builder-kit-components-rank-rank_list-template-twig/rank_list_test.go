package ranklist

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
	if m.ID != "rank_list" {
		t.Fatalf("id = %q, want rank_list", m.ID)
	}
	if m.Kind != "rank" {
		t.Fatalf("kind = %q, want rank", m.Kind)
	}
	if len(m.Props) != 7 {
		t.Fatalf("props len = %d, want 7", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 5 || p.Period != "week" || p.Mid != 1 || p.FillNum != 12 {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 5, Period: "bogus", Mid: 1, FillNum: 12}).Validate(); err == nil {
		t.Fatal("validate bogus period: want error")
	}
	if err := (Props{Num: 5, Period: "week", Mid: 99, FillNum: 12}).Validate(); err == nil {
		t.Fatal("validate bogus mid: want error")
	}
}

func TestResolveByAndTitle(t *testing.T) {
	if got := resolveBy("month"); got != "hits_month" {
		t.Fatalf("resolveBy month = %q", got)
	}
	if got := resolveBy("day"); got != "hits_day" {
		t.Fatalf("resolveBy day = %q", got)
	}
	if got := resolveBy("all"); got != "hits_week" {
		t.Fatalf("resolveBy all = %q", got)
	}
	title, lang := resolveTitle(Props{Period: "week"}, 0)
	if title != "本周排行" || lang != "string_sec_rank" {
		t.Fatalf("title week = (%q, %q)", title, lang)
	}
	title, lang = resolveTitle(Props{Period: "week", TypeName: "动作片"}, 5)
	if title != "动作片" || lang != "" {
		t.Fatalf("title type override = (%q, %q)", title, lang)
	}
}

func TestRenderVod(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{
			{Name: "电影1", Pic: "/p/1.jpg", Href: "/vod/1", Remarks: "更新至10集", Meta: []string{"电影", "2024-01-01"}, TypeID: 1},
		},
		Resolvers: &Resolvers{
			ImgURL: func(p string) string { return "https://cdn" + p },
			EpisodeRemarks: func(w io.Writer, remarks string) error {
				_, err := w.Write([]byte("<b>" + remarks + "</b>"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="rank_list"`) || !strings.Contains(out, `data-mid="1"`) {
		t.Fatalf("shell missing: %s", out)
	}
	if !strings.Contains(out, "本周排行") {
		t.Fatalf("title missing: %s", out)
	}
	if !strings.Contains(out, "电影1") || !strings.Contains(out, `https://cdn/p/1.jpg`) {
		t.Fatalf("item missing: %s", out)
	}
	if !strings.Contains(out, "<b>更新至10集</b>") {
		t.Fatalf("episode remarks missing: %s", out)
	}
	if !strings.Contains(out, "电影") || !strings.Contains(out, "2024-01-01") {
		t.Fatalf("meta missing: %s", out)
	}
}

func TestRenderArtTextOnly(t *testing.T) {
	out := render(t, Config{
		Props: Props{Num: 5, Period: "week", Mid: 2, FillNum: 12},
		Items: []Item{{Name: "小说1", Href: "/art/1", Meta: []string{"作者甲"}}},
	})
	if !strings.Contains(out, "is-text-only") {
		t.Fatalf("art text-only missing: %s", out)
	}
	if strings.Contains(out, "pb-rank-list__poster") {
		t.Fatal("art must not render poster")
	}
	if !strings.Contains(out, "作者甲") {
		t.Fatalf("art meta missing: %s", out)
	}
}

func TestRenderMangaPortrait(t *testing.T) {
	out := render(t, Config{
		Props: Props{Num: 5, Period: "week", Mid: 12, FillNum: 12},
		Items: []Item{{Name: "漫画1", Pic: "/m/1.jpg", Href: "/manga/1", Remarks: "更新至5话", TypeID: 3}},
		Resolvers: &Resolvers{
			TypeCover: func(typeID int) *TypeCover { return &TypeCover{Orient: "v", W: 3, H: 4} },
		},
	})
	if !strings.Contains(out, "pb-rank-list__item--portrait") {
		t.Fatalf("manga portrait missing: %s", out)
	}
	if !strings.Contains(out, "aspect-ratio: 3 / 4") {
		t.Fatalf("aspect ratio missing: %s", out)
	}
	if !strings.Contains(out, `data-mid="12"`) {
		t.Fatalf("data-mid 12 missing: %s", out)
	}
}

func TestRenderFill(t *testing.T) {
	out := render(t, Config{
		Props:     Props{Num: 5, Period: "week", Mid: 1, Fill: true, FillNum: 12},
		Items:     []Item{{Name: "电影1", Href: "/vod/1"}},
		FillItems: []Item{{Name: "点赞1", Pic: "/f/1.jpg", Href: "/vod/9"}},
	})
	if !strings.Contains(out, "rank_fill_up") || !strings.Contains(out, "点赞最多") {
		t.Fatalf("fill missing: %s", out)
	}
	if !strings.Contains(out, "点赞1") {
		t.Fatalf("fill item missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	out := render(t, Config{Props: DefaultProps()})
	if !strings.Contains(out, "暂无排行数据") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Items: []Item{{Name: `<script>alert(1)</script>`, Href: `javascript:alert(1)`}},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
