package rolelist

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
	if m.ID != "role_list" {
		t.Fatalf("id = %q, want role_list", m.ID)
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
	if p.Num != 12 || p.By != "time" || p.Order != "desc" || p.Card != "poster-h" || p.PageURL != "vod/show" {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Num: 12, By: "bogus", Order: "desc", Card: "poster-h"}).Validate(); err == nil {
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

	if !strings.Contains(out, "bili-grid pb-role-list") || !strings.Contains(out, "pb-cover--poster-h") {
		t.Fatalf("grid wrapper missing: %s", out)
	}
	if !strings.Contains(out, "<card><card>") {
		t.Fatalf("cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer:暂无角色>") {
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
	var gotEmptyTitle, gotEmptyPreset string
	render(t, Config{
		Props: Props{Num: 12, By: "time", Order: "desc", Paging: true, PageURL: "vod/show", Card: "poster-h", Ratio: "default"},
		Items: []Item{1},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				gotEmptyTitle = emptyTitle
				gotEmptyPreset = emptyPreset
				return nil
			},
		},
	})
	if gotEmptyTitle != "暂无符合条件的角色" || gotEmptyPreset != "filter" {
		t.Fatalf("footer params = (%s, %s), want (暂无符合条件的角色, filter)", gotEmptyTitle, gotEmptyPreset)
	}
}
