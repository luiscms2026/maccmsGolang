package vodlist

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
	if m.ID != "vod_list" {
		t.Fatalf("id = %q, want vod_list", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if len(m.Props) != 14 {
		t.Fatalf("props len = %d, want 14", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 12 || p.By != "time" || p.Render != "grid" || p.Card != "poster-h" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 12, By: "bogus", Order: "desc", Render: "grid", Card: "poster-h"}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
	if err := (Props{Num: 12, By: "time", Order: "desc", Render: "bogus", Card: "poster-h"}).Validate(); err == nil {
		t.Fatal("validate bogus render: want error")
	}
}

func TestResolveTypeIDAndGridNum(t *testing.T) {
	if got := resolveTypeID("current", 7); got != 7 {
		t.Fatalf("resolveTypeID current = %d, want 7", got)
	}
	if got := gridPagingNum(10); got != 60 {
		t.Fatalf("gridPagingNum(10) = %d, want 60", got)
	}
	if got := gridSectionNum(10); got != 30 {
		t.Fatalf("gridSectionNum(10) = %d, want 30", got)
	}
	if got := gridSectionNum(31); got != 60 {
		t.Fatalf("gridSectionNum(31) = %d, want 60", got)
	}
}

func TestEffectiveCover(t *testing.T) {
	// cross-category (type_id 0, not filter) → locked 16:9.
	if c := effectiveCover(Props{Card: "poster-h", Ratio: "default"}, 0, false, nil); c.Card != "poster-h" || c.Ratio != "16-9" {
		t.Fatalf("cross-category cover = %+v, want 16-9", c)
	}
	// single-category without type-cover and not filter → per-item.
	if c := effectiveCover(Props{Card: "poster-h", Ratio: "default"}, 5, false, nil); !c.PerItem {
		t.Fatal("single-category no type-cover should be per-item")
	}
	// type-cover override.
	if c := effectiveCover(Props{Card: "poster-h", Ratio: "default"}, 5, false, &TypeCover{Orient: "h", Ratio: "16-9"}); c.Card != "poster-h" || c.Ratio != "16-9" {
		t.Fatalf("type cover = %+v", c)
	}
	// filter h169 (paging + vod/show + no type cover).
	if c := effectiveCover(Props{Card: "poster-h", Ratio: "default", Paging: true, PageURL: "vod/show"}, 0, true, nil); c.Card != "poster-h" || c.Ratio != "16-9" {
		t.Fatalf("filter h169 = %+v", c)
	}
}

func TestRenderGrid(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{1, 2},
		Resolvers: &Resolvers{
			CoverClasses: func(card, ratio string) string { return "pb-cover pb-cover--poster-h" },
			Card:         cardResolver(t),
			Paging:       func(w io.Writer) error { _, err := w.Write([]byte("<nav>P</nav>")); return err },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, "bili-grid pb-vod-list") || !strings.Contains(out, "<card><card>") {
		t.Fatalf("grid/cards missing: %s", out)
	}
	if strings.Contains(out, "<nav>P</nav>") {
		t.Fatal("paging=false must omit paging")
	}
}

func TestRenderList(t *testing.T) {
	out := render(t, Config{
		Props: Props{Num: 12, By: "time", Order: "desc", Render: "list", Card: "poster-h", Ratio: "default", PageURL: "vod/show"},
		Items: []Item{"a", "b"},
		Resolvers: &Resolvers{
			ListRow: func(w io.Writer, it Item) error {
				_, err := w.Write([]byte("<row>" + it.(string) + "</row>"))
				return err
			},
		},
	})
	if !strings.Contains(out, `class="rows"`) || !strings.Contains(out, "<row>a</row><row>b</row>") {
		t.Fatalf("list render missing: %s", out)
	}
}

func TestRenderEmpty(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Empty: func(w io.Writer) error { _, err := w.Write([]byte("<empty/>")); return err },
		},
	})
	if !strings.Contains(out, "<empty/>") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func TestRenderSearchDelegation(t *testing.T) {
	var gotMode string
	render(t, Config{
		Props:   DefaultProps(),
		Context: Context{SearchMode: "manga"},
		Resolvers: &Resolvers{
			SearchChild: func(w io.Writer, mode string, p Props) error {
				gotMode = mode
				_, err := w.Write([]byte("<delegated/>"))
				return err
			},
		},
	})
	if gotMode != "manga" {
		t.Fatalf("search mode = %q, want manga", gotMode)
	}
}
