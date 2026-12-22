package vodlistnp2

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
	if m.ID != "vod_list_np2" {
		t.Fatalf("id = %q, want vod_list_np2", m.ID)
	}
	if !m.Palette {
		t.Fatal("palette = false, want true")
	}
	if len(m.Props) != 12 {
		t.Fatalf("props len = %d, want 12", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Title != "热门推荐" || p.Layout != "grid2" || p.Icon != "fire" || p.Num != 12 || p.By != "hits" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 12, By: "bogus", Order: "desc", Layout: "grid2", TitleMode: "custom", TypePick: "all", Icon: "fire", TopTypesIndex: 1}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
}

func TestResolveIcon(t *testing.T) {
	if got := resolveIcon(Props{Icon: "auto"}, "热门电影推荐"); got != "film" {
		t.Fatalf("icon auto 电影 = %q, want film", got)
	}
	if got := resolveIcon(Props{Icon: "auto"}, "热门综艺"); got != "tv" {
		t.Fatalf("icon auto 综艺 = %q, want tv", got)
	}
	if got := resolveIcon(Props{Icon: "auto"}, "热门推荐"); got != "fire" {
		t.Fatalf("icon auto fallback = %q, want fire", got)
	}
}

func TestResolveTypeID(t *testing.T) {
	top := []TypeItem{{TypeID: 2, TypeName: "电影"}, {TypeID: 3, TypeName: "电视剧"}}
	id, row := resolveTypeID(Props{TypePick: "top_types", TopTypesIndex: 2}, 0, top)
	if id != 3 || row == nil || row.TypeID != 3 {
		t.Fatalf("top_types pick = (%d, %+v), want (3, 电视剧)", id, row)
	}
	id, _ = resolveTypeID(Props{TypePick: "category", Type: 0}, 7, top)
	if id != 7 {
		t.Fatalf("category pick fallback = %d, want 7", id)
	}
}

func TestRenderGrid2(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{{VodID: 1, VodName: "电影1", VodPic: "/p/1.jpg", VodHits: 25000}},
		Resolvers: &Resolvers{
			ClickURL: func(it Item) string { return "/vod/1" },
			ImgURL:   func(p string) string { return "https://cdn" + p },
			URL:      func(route string) string { return "/" + route },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="vod_list_np2"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "np2-row--grid2") {
		t.Fatalf("grid2 layout missing: %s", out)
	}
	if !strings.Contains(out, "热门推荐") || !strings.Contains(out, "查看更多") {
		t.Fatalf("head missing: %s", out)
	}
	if !strings.Contains(out, "电影1") || !strings.Contains(out, `https://cdn/p/1.jpg`) {
		t.Fatalf("card missing: %s", out)
	}
	if !strings.Contains(out, "2.5万次观看") {
		t.Fatalf("hits missing: %s", out)
	}
	if !strings.Contains(out, "换一换") || !strings.Contains(out, "data-np2-shuffle") {
		t.Fatalf("shuffle missing: %s", out)
	}
}

func TestRenderCols3(t *testing.T) {
	out := render(t, Config{
		Props: Props{Title: "热门推荐", TitleMode: "custom", Icon: "fire", Layout: "cols3", Num: 12, By: "hits", Order: "desc", TypePick: "all", TopTypesIndex: 1, ShowShuffle: true, ShowMore: true},
		Items: []Item{{VodID: 1, VodName: "x", VodPic: "/p.jpg"}},
	})
	if !strings.Contains(out, "np2-row--cols3") || !strings.Contains(out, "np2-v3") {
		t.Fatalf("cols3 layout missing: %s", out)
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
		Items: []Item{{VodID: 1, VodName: `<script>alert(1)</script>`, VodPic: "x"}},
		Resolvers: &Resolvers{
			ClickURL: func(it Item) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
