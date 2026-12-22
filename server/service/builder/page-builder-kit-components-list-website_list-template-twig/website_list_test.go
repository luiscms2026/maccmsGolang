package websitelist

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
		_, err := w.Write([]byte("<row>"))
		return err
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "website_list" {
		t.Fatalf("id = %q, want website_list", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if len(m.Props) != 8 {
		t.Fatalf("props len = %d, want 8", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 8 || p.By != "hits" || p.Order != "desc" || p.Card != "poster-h" || p.PageURL != "website/show" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 8, By: "bogus", Order: "desc", Card: "poster-h"}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
}

func TestRenderRows(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []Item{1, 2},
		Resolvers: &Resolvers{
			CoverClasses: func(p Props) string { return "pb-cover pb-cover--poster-h" },
			Card:         cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				_, err := w.Write([]byte("<footer:" + emptyTitle + ">"))
				return err
			},
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, "rows pb-website-list") || !strings.Contains(out, "pb-cover--poster-h") {
		t.Fatalf("rows wrapper missing: %s", out)
	}
	if !strings.Contains(out, "<row><row>") {
		t.Fatalf("cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer:暂无内容>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func TestRenderTypeCoverOverride(t *testing.T) {
	var gotCard string
	render(t, Config{
		Props:   DefaultProps(),
		Items:   []Item{1},
		Context: Context{CurTypeID: 9},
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
}

func TestRenderEmptyNoRows(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				if hasItems {
					t.Fatal("hasItems must be false for empty list")
				}
				_, err := w.Write([]byte("<footer>"))
				return err
			},
		},
	})
	if strings.Contains(out, "rows pb-website-list") {
		t.Fatal("rows wrapper must be omitted for empty list")
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatal("footer must still render")
	}
}

func TestRenderPagingFooter(t *testing.T) {
	var gotEmptyTitle string
	render(t, Config{
		Props: Props{Num: 8, By: "hits", Order: "desc", Paging: true, PageURL: "website/show", Card: "poster-h", Ratio: "default"},
		Items: []Item{1},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				gotEmptyTitle = emptyTitle
				return nil
			},
		},
	})
	if gotEmptyTitle != "暂无符合条件的网址" {
		t.Fatalf("empty title = %q, want 暂无符合条件的网址", gotEmptyTitle)
	}
}
