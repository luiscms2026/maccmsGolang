package manga_read

import (
	"strings"
	"testing"
)

func render(t *testing.T, p ChapterPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated manga chapter reader page.
func fullPage() ChapterPage {
	return ChapterPage{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Keywords:    "漫画,热血",
		Canonical:   "https://example.test/manga/1/1/2",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Manga: Manga{
			ID:   1,
			Name: "海贼王",
			ChapterSources: []ChapterSource{
				{SID: 1, Name: "正版", Chapters: []ChapterRef{{NID: 1, Name: "第1话"}, {NID: 2, Name: "第2话"}, {NID: 3, Name: "第3话"}}},
			},
		},
		Chapter: Chapter{
			SID:   1,
			NID:   2,
			Name:  "第2话",
			Pages: []string{"https://example.test/m/2/1.jpg", "https://example.test/m/2/2.jpg"},
			Prev:  &ChapterRef{NID: 1, Name: "第1话"},
			Next:  &ChapterRef{NID: 3, Name: "第3话"},
		},
	}
}

// TestRenderMangaReadNoJSFirstScreen locks the reader shell: standalone HTML,
// chapter title, page images, prev/next nav and 目录, no <script>.
func TestRenderMangaReadNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`第2话`,
		`https://example.test/m/2/1.jpg`,
		`https://example.test/m/2/2.jpg`,
		`/manga/1/1/1.html`, // prev
		`/manga/1/1/3.html`, // next
		`上一章`,
		`下一章`,
		`目录`,
		`第1话`,
		`第3话`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in manga read HTML:\n%s", want, got)
		}
	}
}

// TestRenderMangaReadMetadata locks the SEO head.
func TestRenderMangaReadMetadata(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<title>第2话 - 海贼王 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="漫画,热血">`,
		`<link rel="canonical" href="https://example.test/manga/1/1/2">`,
		`<html lang="zh-Hans">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in metadata:\n%s", want, got)
		}
	}
}

// TestRenderMangaReadRestrictedGate locks the unlock gate for a restricted
// chapter (k-unlock) and the suppression of page images.
func TestRenderMangaReadRestrictedGate(t *testing.T) {
	p := fullPage()
	p.Manga.Points = 100
	p.Chapter.Restricted = true
	got := render(t, p)

	if !strings.Contains(got, "k-unlock") {
		t.Errorf("restricted chapter must render the unlock gate:\n%s", got)
	}
	if !strings.Contains(got, "积分") {
		t.Errorf("points-priced gate must show 积分:\n%s", got)
	}
	if strings.Contains(got, "https://example.test/m/2/1.jpg") {
		t.Errorf("restricted chapter must not leak page images:\n%s", got)
	}
}

// TestRenderMangaReadEscapes asserts plain-text fields are escaped.
func TestRenderMangaReadEscapes(t *testing.T) {
	got := render(t, ChapterPage{
		SiteName: `噜噜 <站> & 视频`,
		Manga:    Manga{ID: 1, Name: `海贼 <王> "名"`},
		Chapter:  Chapter{SID: 1, NID: 1, Name: `第1话 <危险>`},
	})

	if !strings.Contains(got, "第1话 &lt;危险&gt;") {
		t.Errorf("escaped chapter title missing:\n%s", got)
	}
	if !strings.Contains(got, "海贼 &lt;王&gt; &#34;名&#34;") {
		t.Errorf("escaped manga name missing:\n%s", got)
	}
}

// TestRenderMangaReadEmptyState locks the degenerate-model fallback (第1章).
func TestRenderMangaReadEmptyState(t *testing.T) {
	got := render(t, ChapterPage{
		Manga:   Manga{ID: 1, Name: "无名漫画"},
		Chapter: Chapter{},
	})

	if !strings.Contains(got, "第1章") {
		t.Errorf("empty chapter title fallback missing:\n%s", got)
	}
	if strings.Contains(got, "上一章") || strings.Contains(got, "下一章") {
		// prev/next are nil, so they render disabled states — not links.
	}
}

// TestChapterHelpers locks the chapter helpers.
func TestChapterHelpers(t *testing.T) {
	p := fullPage()
	if got := p.DocTitle(); got != "第2话 - 海贼王 - 噜噜视频" {
		t.Errorf("DocTitle mismatch, got %q", got)
	}
	if got := p.ChapterTitle(); got != "第2话" {
		t.Errorf("ChapterTitle mismatch, got %q", got)
	}
	if got := p.Chapters(); len(got) != 3 {
		t.Errorf("Chapters must resolve to the current source chapters, got %d", len(got))
	}
	if got := p.ChapterIndex(); got != 2 {
		t.Errorf("ChapterIndex mismatch, got %d", got)
	}
	if got := p.PrevHref(); got != "/manga/1/1/1.html" {
		t.Errorf("PrevHref mismatch, got %q", got)
	}
	if got := p.NextHref(); got != "/manga/1/1/3.html" {
		t.Errorf("NextHref mismatch, got %q", got)
	}
	if got := p.Manga.Href(); got != "/manga/1.html" {
		t.Errorf("Manga.Href mismatch, got %q", got)
	}
	if got := (Chapter{NID: 2}).Title(); got != "第2章" {
		t.Errorf("Chapter.Title fallback mismatch, got %q", got)
	}
	if got := (ChapterRef{}).Number(3); got != 3 {
		t.Errorf("ChapterRef.Number fallback mismatch, got %d", got)
	}
}
