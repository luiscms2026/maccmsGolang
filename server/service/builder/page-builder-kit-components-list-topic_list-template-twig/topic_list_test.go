package topiclist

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
	if m.ID != "topic_list" {
		t.Fatalf("id = %q, want topic_list", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if len(m.Props) != 7 {
		t.Fatalf("props len = %d, want 7", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 8 || p.By != "hits" || p.Order != "desc" || p.Card != "poster-h" || p.PageURL != "topic/index" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 8, By: "bogus", Order: "desc", Card: "poster-h"}).Validate(); err == nil {
		t.Fatal("validate bogus by: want error")
	}
}

func TestRenderGrid(t *testing.T) {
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

	if !strings.Contains(out, "bili-grid pb-topic-list") || !strings.Contains(out, "pb-cover--poster-h") {
		t.Fatalf("grid wrapper missing: %s", out)
	}
	if !strings.Contains(out, "<card><card>") {
		t.Fatalf("cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer:暂无内容>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func TestRenderEmptyNoGrid(t *testing.T) {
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
	if strings.Contains(out, "bili-grid") {
		t.Fatal("grid must be omitted for empty list")
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatal("footer must still render")
	}
}

func TestRenderPagingFooter(t *testing.T) {
	var gotEmptyTitle string
	render(t, Config{
		Props: Props{Num: 8, By: "hits", Order: "desc", Paging: true, PageURL: "topic/index", Card: "poster-h", Ratio: "default"},
		Items: []Item{1},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				gotEmptyTitle = emptyTitle
				return nil
			},
		},
	})
	if gotEmptyTitle != "暂无专题" {
		t.Fatalf("empty title = %q, want 暂无专题", gotEmptyTitle)
	}
}
