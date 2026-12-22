package manga_index

import (
	"strings"
	"testing"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderMangaIndexNoJSFirstScreen locks the comic channel home shell: a
// standalone HTML document whose rails (最近更新/热门漫画/分类) and cards are
// served without JavaScript.
func TestRenderMangaIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "漫画",
		Title:     "漫画 - 噜噜视频",
		Canonical: "https://example.test/manga",
		Robots:    "index,follow",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/manga"},
			{Lang: "zh-Hant", Href: "/zh-Hant/manga"},
		},
		Latest: []Card{{ID: 1, Name: "海贼王", URL: "/manga/1.html", Pic: "/p/1.jpg", Remarks: "连载", LatestChapter: "第100话"}},
		Hot:    []Card{{ID: 2, Name: "火影忍者", URL: "/manga/2.html", Pic: "/p/2.jpg"}},
		Types: []TypeSection{
			{ID: 5, En: "hotblood", Name: "热血", Items: []Card{{ID: 3, Name: "死神", Pic: "/p/3.jpg", Meta: "热血", ShowMeta: true}}},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>漫画 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/manga">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/manga">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/manga">`,
		`最近更新`,
		`热门漫画`,
		`热血`,
		`href="/manga/1.html"`,
		`海贼王`,
		`第100话`,
		`连载`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in manga index HTML:\n%s", want, got)
		}
	}
}

// TestRenderMangaIndexEscapes asserts card fields are escaped and unsafe URL
// schemes neutralized.
func TestRenderMangaIndexEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "漫画",
		Latest: []Card{
			{Name: "海贼王 <b>危险</b>", URL: "javascript:alert(1)", Remarks: "连载 <b>!</b>", LatestChapter: "第100话 & 续"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "海贼王 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card name missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderMangaIndexEmptyState asserts an itemless page renders the empty
// rails without JavaScript.
func TestRenderMangaIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "漫画"})

	if !strings.Contains(got, "暂无最近更新") || !strings.Contains(got, "暂无热门漫画") {
		t.Errorf("empty-rail placeholders missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestCardHrefAndDocTitle locks the card link fallback and title composition.
func TestCardHrefAndDocTitle(t *testing.T) {
	if got := (Card{URL: "/manga/1.html", ID: 1}).Href(); got != "/manga/1.html" {
		t.Errorf("explicit URL must win, got %q", got)
	}
	if got := (Card{ID: 1}).Href(); got != "/manga/1.html" {
		t.Errorf("id-derived manga URL mismatch, got %q", got)
	}
	if got := (Card{}).Href(); got != "#" {
		t.Errorf("id-less card must fall back to #, got %q", got)
	}
	if got := (Page{Title: "显式"}).DocTitle(); got != "显式" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{PageTitle: "漫画", SiteName: "噜噜视频"}).DocTitle(); got != "漫画 - 噜噜视频" {
		t.Errorf("fallback title mismatch, got %q", got)
	}
	if got := (Page{}).DocTitle(); got != "漫画 - " {
		t.Errorf("default title must fall back to 漫画 - (empty site), got %q", got)
	}
}
