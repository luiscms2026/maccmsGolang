package livelist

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

func cardResolver(t *testing.T) func(io.Writer, LiveItem) error {
	return func(w io.Writer, it LiveItem) error {
		_, err := w.Write([]byte("<card>" + it.LiveName + "</card>"))
		return err
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "live_list" {
		t.Fatalf("id = %q, want live_list", m.ID)
	}
	if m.Kind != "content" {
		t.Fatalf("kind = %q, want content", m.Kind)
	}
	if len(m.Props) != 6 {
		t.Fatalf("props len = %d, want 6", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Num != 8 || p.Paging || p.PageURL != "live/show" || p.Card != "poster-h" || p.Ratio != "default" {
		t.Fatalf("defaults = %+v, want num 8 paging false pageurl live/show card poster-h ratio default", p)
	}
	if err := (Props{Num: 8, Card: "poster-h"}).Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := (Props{Num: 60, Card: "poster-h"}).Validate(); err == nil {
		t.Fatal("validate num 60: want error")
	}
	if err := (Props{Num: 8, Card: "bogus"}).Validate(); err == nil {
		t.Fatal("validate card bogus: want error")
	}
}

func TestGridNumAndFetchArgs(t *testing.T) {
	if gridNum(8, false) != 8 {
		t.Fatal("gridNum(8,false) != 8")
	}
	if gridNum(8, true) != 60 {
		t.Fatal("gridNum(8,true) != 60")
	}
	if gridNum(61, true) != 120 {
		t.Fatal("gridNum(61,true) != 120")
	}
	args := FetchArgs(Props{Num: 8, Paging: true, PageURL: "live/show", Cate: 3}, Context{})
	if args["num"] != 60 || args["cate"] != 3 || args["paging"] != true || args["pageurl"] != "live/show" {
		t.Fatalf("fetch args = %v, want num 60 cate 3 paging true pageurl live/show", args)
	}
	if got := resolveCateID(Props{Cate: 0}, Context{LiveCateID: 5}); got != 5 {
		t.Fatalf("resolveCateID = %d, want 5", got)
	}
}

func TestRenderGrid(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Items: []LiveItem{{LiveID: 1, LiveName: "直播间1"}, {LiveID: 2, LiveName: "直播间2"}},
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

	if !strings.Contains(out, "bili-grid pb-live-list") || !strings.Contains(out, "pb-cover--poster-h") {
		t.Fatalf("grid wrapper missing: %s", out)
	}
	if !strings.Contains(out, "<card>直播间1</card>") || !strings.Contains(out, "<card>直播间2</card>") {
		t.Fatalf("cards missing: %s", out)
	}
	if !strings.Contains(out, "<footer:暂无内容>") {
		t.Fatalf("footer missing default empty title: %s", out)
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
	var gotUsePaging, gotEmptyTitle, gotEmptyPreset string
	out := render(t, Config{
		Props: Props{Num: 8, Paging: true, PageURL: "live/show", Card: "poster-h", Ratio: "default"},
		Items: []LiveItem{{LiveID: 1, LiveName: "x"}},
		Resolvers: &Resolvers{
			Card: cardResolver(t),
			Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
				gotUsePaging = boolStr(usePaging)
				gotEmptyTitle = emptyTitle
				gotEmptyPreset = emptyPreset
				return nil
			},
		},
	})
	if gotUsePaging != "true" || gotEmptyTitle != "暂无直播" || gotEmptyPreset != "filter" {
		t.Fatalf("footer params = (%s, %s, %s), want (true, 暂无直播, filter)", gotUsePaging, gotEmptyTitle, gotEmptyPreset)
	}
	if !strings.Contains(out, "<card>x</card>") {
		t.Fatal("card missing")
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
