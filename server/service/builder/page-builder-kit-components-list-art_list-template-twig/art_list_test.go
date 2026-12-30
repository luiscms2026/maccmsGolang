package artlist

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

func cardRenderer() CardRenderer {
	return func(w io.Writer, item Item) error {
		_, err := io.WriteString(w, "<card/>")
		return err
	}
}

func rowRenderer() RowRenderer {
	return func(w io.Writer, item Item, opts RowOpts) error {
		_, err := io.WriteString(w, "<row/>")
		return err
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "art_list" || m.Category != "list" || m.Kind != "content" {
		t.Fatalf("identity = %+v", m)
	}
	if len(m.Props) != 13 {
		t.Fatalf("schema prop count = %d, want 13", len(m.Props))
	}
}

func TestDefaults(t *testing.T) {
	p := DefaultProps()
	if p.Num != 8 || p.By != "time" || p.Order != "desc" || p.Render != "grid" || p.Card != "poster-v" {
		t.Fatalf("defaults = %+v", p)
	}
}

func TestGridPagingNum(t *testing.T) {
	if gridPagingNum(8) != 60 {
		t.Fatalf("gridPagingNum(8) = %d, want 60", gridPagingNum(8))
	}
	if gridPagingNum(60) != 60 {
		t.Fatalf("gridPagingNum(60) = %d, want 60", gridPagingNum(60))
	}
	if gridPagingNum(61) != 120 {
		t.Fatalf("gridPagingNum(61) = %d, want 120", gridPagingNum(61))
	}
}

func TestListTypeID(t *testing.T) {
	cases := []struct {
		raw  any
		cur  int
		want int
	}{
		{"current", 7, 7},
		{0, 7, 7},
		{"0", 7, 7},
		{0, 0, 0},
		{5, 7, 5},
		{float64(3), 7, 3},
	}
	for _, c := range cases {
		if got := listTypeID(c.raw, c.cur); got != c.want {
			t.Fatalf("listTypeID(%v, %d) = %d, want %d", c.raw, c.cur, got, c.want)
		}
	}
}

func TestRenderGridDefault(t *testing.T) {
	cfg := Config{
		Props:     DefaultProps(),
		Items:     []Item{map[string]any{"type_id": 1}, map[string]any{"type_id": 1}},
		Resolvers: &Resolvers{Card: cardRenderer()},
	}
	out := render(t, cfg)
	if strings.Count(out, "<card/>") != 2 {
		t.Fatalf("expected 2 cards: %s", out)
	}
	if !strings.Contains(out, "bili-grid pb-art-list") {
		t.Fatalf("missing grid container: %s", out)
	}
}

func TestRenderListRows(t *testing.T) {
	cfg := Config{
		Props:     Props{Render: RenderList, Num: 8, By: ByTime, Order: OrderDesc, Card: CardPosterV, Ratio: DefaultRatio, ListVariant: ListVariantPlain, PageURL: DefaultPageURL, EmptyTitleLang: DefaultEmptyLang, ColNum: DefaultColNum},
		Items:     []Item{map[string]any{"type_id": 1}},
		Resolvers: &Resolvers{Row: rowRenderer()},
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<row/>") {
		t.Fatalf("list rows missing: %s", out)
	}
	if !strings.Contains(out, "rows--art-text") {
		t.Fatalf("missing rows--art-text: %s", out)
	}
}

func TestRenderSplit(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{
			map[string]any{"type_id": 1}, // cover
			map[string]any{"type_id": 2}, // text
		},
		Resolvers: &Resolvers{
			Card: cardRenderer(),
			TypeLayout: func(id int) string {
				if id == 2 {
					return LayoutText
				}
				return LayoutCover
			},
			TextCols: func(w io.Writer, items []Item, colNum int) error {
				_, err := io.WriteString(w, "<textcols/>")
				return err
			},
		},
	}
	out := render(t, cfg)
	if !strings.Contains(out, "<card/>") {
		t.Fatalf("split cover card missing: %s", out)
	}
	if !strings.Contains(out, "<textcols/>") {
		t.Fatalf("split text cols missing: %s", out)
	}
}

func TestRenderEmptyFooter(t *testing.T) {
	cfg := Config{
		Props:     DefaultProps(),
		Resolvers: &Resolvers{Empty: func(w io.Writer, p EmptyProps) error { _, err := io.WriteString(w, "["+p.Title+"]"); return err }},
	}
	out := render(t, cfg)
	if !strings.Contains(out, "[暂无内容]") {
		t.Fatalf("default empty title missing: %s", out)
	}
	// paging -> filter empty title.
	cfg.Props.Paging = true
	out = render(t, cfg)
	if !strings.Contains(out, "[暂无符合条件的文章]") {
		t.Fatalf("paging empty title missing: %s", out)
	}
}
