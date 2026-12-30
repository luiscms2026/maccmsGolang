package manga_detail

import (
	"strings"
	"testing"
)

func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated manga detail page for positive-path assertions.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:    "噜噜视频",
		Title:       "海贼王 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "漫画,热血",
		Canonical:   "https://example.test/manga/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Manga: Manga{
			ID:        1,
			Name:      "海贼王",
			Pic:       "https://example.test/manga/1.jpg",
			Remarks:   "连载中",
			Blurb:     "航海冒险",
			Author:    "尾田荣一郎",
			Hits:      1000,
			UpdatedAt: "2026-01-01",
			ChapterSources: []ChapterSource{
				{SID: 1, Name: "正版", Chapters: []ChapterRef{{NID: 1, Name: "第1话"}, {NID: 2, Name: "第2话"}}},
			},
		},
	}
}

// TestRenderMangaDetailNoJSFirstScreen locks the detail shell: standalone
// HTML, name in <h1>, badges, 开始阅读 action, chapter directory, no <script>.
func TestRenderMangaDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<h1>海贼王</h1>`,
		`连载中`,
		`开始阅读`,
		`全部章节`,
		`第1话`,
		`第2话`,
		`尾田荣一郎`,
		`/manga/1/1/1.html`, // 开始阅读 target (first source, first chapter)
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in manga detail HTML:\n%s", want, got)
		}
	}
}

// TestRenderMangaDetailMetadata locks the SEO head and the absence of social
// cards (manga is not in SocialMeta::KINDS).
func TestRenderMangaDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<title>海贼王 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="漫画,热血">`,
		`<link rel="canonical" href="https://example.test/manga/1">`,
		`<meta name="robots" content="index,follow">`,
		`<html lang="zh-Hans">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in metadata:\n%s", want, got)
		}
	}
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") || strings.Contains(got, "ld+json") {
		t.Errorf("manga detail must not emit social meta / JSON-LD:\n%s", got)
	}
}

// TestRenderMangaDetailEscapes asserts the intro/content fields are escaped.
func TestRenderMangaDetailEscapes(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜视频",
		Manga: Manga{
			Name:    `海贼 <王> "名" & 详情`,
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
		},
	})

	if !strings.Contains(got, "海贼 &lt;王&gt; &#34;名&#34; &amp; 详情") {
		t.Errorf("escaped name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<i>斜体</i>") {
		t.Errorf("intro markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
}

// TestRenderMangaDetailEmptyState locks the degenerate-model fallback.
func TestRenderMangaDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{})

	if !strings.Contains(got, "<title>漫画详情</title>") {
		t.Errorf("empty manga title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无封面") {
		t.Errorf("empty cover placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无章节") {
		t.Errorf("empty directory placeholder missing:\n%s", got)
	}
	// Chapterless manga renders a DISABLED 开始阅读 action (a span, not a link).
	if !strings.Contains(got, `class="novel-detail-page__primary-action is-disabled" aria-disabled="true"`) {
		t.Errorf("chapterless manga must render a disabled 开始阅读 action:\n%s", got)
	}
	if strings.Contains(got, `class="novel-detail-page__primary-action" href=`) {
		t.Errorf("chapterless manga must not render an enabled 开始阅读 link:\n%s", got)
	}
}

// TestMangaHelpers locks the manga row helpers.
func TestMangaHelpers(t *testing.T) {
	m := fullPage().Manga
	if got := m.DisplayName(); got != "海贼王" {
		t.Errorf("DisplayName mismatch, got %q", got)
	}
	if got := (Manga{}).DisplayName(); got != "未命名漫画" {
		t.Errorf("empty DisplayName mismatch, got %q", got)
	}
	if got := m.Intro(); got != "航海冒险" {
		t.Errorf("Intro must prefer blurb, got %q", got)
	}
	if got := m.AuthorName(); got != "尾田荣一郎" {
		t.Errorf("AuthorName mismatch, got %q", got)
	}
	if got := m.LatestTitle(); got != "第2话" {
		t.Errorf("LatestTitle mismatch, got %q", got)
	}
	if got := m.ReadHref(); got != "/manga/1/1/1.html" {
		t.Errorf("ReadHref mismatch, got %q", got)
	}
	if got := m.ChapterHref(1, 2); got != "/manga/1/1/2.html" {
		t.Errorf("ChapterHref mismatch, got %q", got)
	}
	if got := m.Sources(); len(got) != 1 {
		t.Errorf("Sources must drop empty sources, got %d", len(got))
	}
}
