package mangalist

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

func cardResolver(t *testing.T) func(io.Writer, Item) error {
	return func(w io.Writer, it Item) error {
		_, err := w.Write([]byte("<card>"))
		return err
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "manga_list" {
		t.Fatalf("id = %q, want manga_list", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if len(m.Props) != 11 {
		t.Fatalf("props len = %d, want 11", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 10 || p.Render != "grid" || p.Card != "poster-v" || p.Ratio != "3-4" {
		t.Fatalf("defaults = %+v, want num 10 render grid card poster-v ratio 3-4", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 10, By: "bogus", Order: "desc", Render: "grid", Card: "poster-v"}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
}

func TestRequestByOrder(t *testing.T) {
	if got := requestBy(Context{By: "hits"}, Props{By: "time"}); got != "hits" {
		t.Fatalf("requestBy param = %q, want hits", got)
	}
	if got := requestBy(Context{}, Props{By: "time"}); got != "time" {
		t.Fatalf("requestBy fallback = %q, want time", got)
	}
	if got := requestOrder(Context{Order: "ASC"}, Props{Order: "desc"}); got != "asc" {
		t.Fatalf("requestOrder = %q, want asc", got)
	}
	if got := requestOrder(Context{Order: "bogus"}, Props{Order: "desc"}); got != "desc" {
		t.Fatalf("requestOrder bogus = %q, want desc", got)
	}
}

func TestResolveTypeIDAndGridPagingNum(t *testing.T) {
	if got := resolveTypeID("current", 7); got != 7 {
		t.Fatalf("resolveTypeID current = %d, want 7", got)
	}
	if got := resolveTypeID(0, 7); got != 7 {
		t.Fatalf("resolveTypeID 0 with cur = %d, want 7", got)
	}
	if got := resolveTypeID(3, 0); got != 3 {
		t.Fatalf("resolveTypeID 3 = %d, want 3", got)
	}
	if gridPagingNum(10) != 60 {
		t.Fatalf("gridPagingNum(10) = %d, want 60", gridPagingNum(10))
	}
	if gridPagingNum(61) != 120 {
		t.Fatalf("gridPagingNum(61) = %d, want 120", gridPagingNum(61))
	}
}

func TestRenderGrid(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{1, 2},
		Resolvers: &Resolvers{
			CoverClasses: func(p Props) string { return "pb-cover pb-cover--poster-v" },
			Card:         cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				_, err := w.Write([]byte("<footer:" + emptyTitle + ">"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, "bili-grid pb-manga-list") || !strings.Contains(out, "pb-cover--poster-v") {
		t.Fatalf("grid wrapper missing: %s", out)
	}
	if !strings.Contains(out, "<card><card>") {
		t.Fatalf("cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer:暂无内容>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func TestRenderSlider(t *testing.T) {
	out := render(t, Config{
		Props: Props{Num: 10, By: "time", Order: "desc", Render: "slider", Card: "poster-v", Ratio: "3-4", PageURL: "manga/show", EmptyTitleLang: "string_no_have"},
		Items: []Item{1},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
		},
	})
	if !strings.Contains(out, "pb-scroll-row") || !strings.Contains(out, "data-pb-scroll-row") {
		t.Fatalf("slider wrapper missing: %s", out)
	}
	if strings.Contains(out, "bili-grid") {
		t.Fatal("slider must not render grid")
	}
}

func TestRenderSearchCount(t *testing.T) {
	out := render(t, Config{
		Props:   Props{Num: 10, By: "time", Order: "desc", Render: "grid", PageURL: "manga/search", Card: "poster-v", Ratio: "3-4", EmptyTitleLang: "string_no_have"},
		Items:   []Item{1},
		Total:   42,
		Context: Context{WD: "热血"},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
		},
	})
	if !strings.Contains(out, "共 42 部") || !strings.Contains(out, "热血") {
		t.Fatalf("search count missing: %s", out)
	}
}

func TestRenderTypeCoverOverride(t *testing.T) {
	var gotCard string
	out := render(t, Config{
		Props:   DefaultProps(),
		Items:   []Item{1},
		Context: Context{TypeID: 9},
		Resolvers: &Resolvers{
			TypeCover: func(typeID int) *TypeCover { return &TypeCover{Orient: "h", Ratio: "16-9"} },
			CoverClasses: func(p Props) string {
				gotCard = p.Card
				return "pb-cover"
			},
			Card: cardResolver(t),
		},
	})
	if gotCard != "poster-h" {
		t.Fatalf("cover override card = %q, want poster-h", gotCard)
	}
	_ = out
}

func TestRenderEmpty(t *testing.T) {
	out := render(t, Config{Props: DefaultProps()})
	if strings.Contains(out, "bili-grid") || strings.Contains(out, "pb-scroll-row") {
		t.Fatalf("empty list must not render body: %q", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props:   Props{Num: 10, By: "time", Order: "desc", Render: "grid", PageURL: "manga/search", Card: "poster-v", Ratio: "3-4", EmptyTitleLang: "string_no_have"},
		Items:   []Item{1},
		Total:   3,
		Context: Context{WD: `<script>alert(1)</script>`},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("wd must be HTML-escaped")
	}
}
