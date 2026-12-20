package share_code

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShareCodePage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the share-code page is a standalone HTML
// document whose toolbar and (empty) grid are served server-side and escaped,
// with no <script> dependency. It also locks the page shell tag
// `data-k-auto-ov="share-code"`.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "看剧站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page" data-k-auto-ov="share-code">`) {
		t.Errorf("share-code page shell missing its data-k-auto-ov tag:\n%s", got)
	}
	if !strings.Contains(got, "<title>片单分享 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderNoBackBarOrHeading locks the kanju share-code fragment structure:
// unlike mine/explore/detail (and the generic list shell), this page renders no
// page bar, no back link and no <h1> heading — its heading lives only in
// <title>.
func TestRenderNoBackBarOrHeading(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "看剧站"})

	for _, marker := range []string{"k-page__bar", "k-page__title", "k-page__back", "<h1", "</h1>"} {
		if strings.Contains(got, marker) {
			t.Errorf("share-code page must not render %q:\n%s", marker, got)
		}
	}
}

// TestRenderToolbar locks the shared playlist toolbar: the hot/new sort tabs
// (hot active, new inactive because Playlist::shareCode never passes pl_sort),
// the enter-code button and the search form, with exact tags/attributes.
func TestRenderToolbar(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-pltoolbar">`) {
		t.Errorf("playlist toolbar missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-tabs__group" role="tablist" aria-label="片单排序">`) {
		t.Errorf("sort tablist missing:\n%s", got)
	}
	// Hot is active by default (pl_sort|default('hot')).
	if !strings.Contains(got, `<button type="button" role="tab" class="is-active" data-k-pl-sort="hot" aria-selected="true">热门</button>`) {
		t.Errorf("hot tab not rendered active:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" role="tab" class="" data-k-pl-sort="new" aria-selected="false">最新</button>`) {
		t.Errorf("new tab not rendered inactive:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-pltoolbar__code" data-k-open="share-code">输入分享码</button>`) {
		t.Errorf("enter-code button missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-plsearch" action="/search" method="get" role="search">`) {
		t.Errorf("search form missing or wrong method/action:\n%s", got)
	}
	if !strings.Contains(got, `<input class="k-plsearch__input" type="search" name="wd" placeholder="搜索片单标题或简介" aria-label="搜索片单标题或简介">`) {
		t.Errorf("search input missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="submit" class="k-plsearch__submit">搜索</button>`) {
		t.Errorf("search submit missing:\n%s", got)
	}
	// Search icon svg (icon.twig name=search size=16, stroke 1.8).
	if !strings.Contains(got, `<span class="k-plsearch__icon" aria-hidden="true"><svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.6-3.6"/></svg></span>`) {
		t.Errorf("search icon svg missing:\n%s", got)
	}
}

// TestRenderEmptyGrid asserts the default (controller) state: items is empty,
// the k-plgrid still renders with aria-hidden="true", and no card is emitted.
func TestRenderEmptyGrid(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-plgrid" aria-hidden="true">`) {
		t.Errorf("aria-hidden grid missing:\n%s", got)
	}
	if strings.Contains(got, "k-plcard") {
		t.Errorf("empty items must not render a card:\n%s", got)
	}
}

// TestRenderCards asserts the card loop with items, locking href, cover, title,
// meta line, tabindex=-1 and the empty img alt.
func TestRenderCards(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Items: []PlaylistCard{
			{ID: 42, Title: "我的片单", Sub: "公开", Num: 5, Pic: "/a.jpg"},
			{ID: 7, Title: "周末片单", Sub: "", Num: 0, Pic: ""},
		},
	})

	if !strings.Contains(got, `<a class="k-plcard" href="/playlists/42" tabindex="-1">`) {
		t.Errorf("card link href/tabindex missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/a.jpg" alt="" loading="lazy" decoding="async">`) {
		t.Errorf("card cover img missing or wrong attrs:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-plcard__title">我的片单</span>`) {
		t.Errorf("card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-plcard__meta">公开 · 5 部影片</span>`) {
		t.Errorf("card meta missing for populated item:\n%s", got)
	}
	// Empty sub/num reproduce the literal v11 `sub|default('') · num|default(0) 部影片`.
	if !strings.Contains(got, `<span class="k-plcard__meta"> · 0 部影片</span>`) {
		t.Errorf("card meta missing for empty item:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-plcard" href="/playlists/7" tabindex="-1">`) {
		t.Errorf("second card link missing:\n%s", got)
	}
}

// TestRenderPlaceholderFallback asserts an empty pic falls back to the
// placeholder poster (v11 empty `_pic` resolves to the placeholder `_ph`).
func TestRenderPlaceholderFallback(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Items:    []PlaylistCard{{ID: 1, Title: "片单"}},
	})

	if !strings.Contains(got, `<img src="/static/images/placeholder/poster-1.svg" alt="" loading="lazy" decoding="async">`) {
		t.Errorf("placeholder poster fallback missing:\n%s", got)
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: explicit title with
// site name appended, empty title falls back to "片单分享", bare title without
// site name.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, ShareCodePage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back", func(t *testing.T) {
		got := render(t, ShareCodePage{SiteName: "站"})
		if !strings.Contains(got, "<title>片单分享 - 站</title>") {
			t.Errorf("empty title must fall back to 片单分享:\n%s", got)
		}
	})
	t.Run("bare-title-without-site", func(t *testing.T) {
		got := render(t, ShareCodePage{Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderEscaping asserts text fields are context-escaped by html/template.
func TestRenderEscaping(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Items: []PlaylistCard{{
			ID:    1,
			Title: `合成 <片单> "标题" & 分享`,
			Sub:   `<b>公开</b>`,
			Num:   3,
		}},
	})

	const escTitle = "合成 &lt;片单&gt; &#34;标题&#34; &amp; 分享"
	const escSub = "&lt;b&gt;公开&lt;/b&gt;"
	if !strings.Contains(got, `<span class="k-plcard__title">`+escTitle+`</span>`) {
		t.Errorf("card title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-plcard__meta">`+escSub+` · 3 部影片</span>`) {
		t.Errorf("card sub not escaped:\n%s", got)
	}
	if strings.Contains(got, "<片单>") || strings.Contains(got, "<b>公开</b>") {
		t.Errorf("raw markup leaked into output:\n%s", got)
	}
}

// TestRenderURLEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template.
func TestRenderURLEscaping(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/playlists/share-code?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/playlists/share-code?a=1&b=2"},
			{Lang: "en", Href: "/en/playlists/share-code?a=1&b=2"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/playlists/share-code?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/playlists/share-code?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/playlists/share-code?a=1&amp;b=2">`) {
		t.Errorf("ampersand in en alternate href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderCanonicalNeutralized asserts an unsafe canonical scheme is
// neutralized by html/template's URL sanitizer.
func TestRenderCanonicalNeutralized(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "站", Canonical: "javascript:alert(1)"})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe canonical scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe canonical scheme not neutralized:\n%s", got)
	}
}

// TestRenderCardPicNeutralized asserts an unsafe card cover URL is neutralized
// rather than emitted as an executable javascript: src.
func TestRenderCardPicNeutralized(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Items:    []PlaylistCard{{ID: 1, Title: "片单", Pic: "javascript:alert(1)"}},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe cover URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe cover URL not neutralized:\n%s", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang) are applied when
// fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>片单分享 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
}

// TestRenderCustomLang asserts a non-default lang drives the html attribute.
func TestRenderCustomLang(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "站", Lang: "en"})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("custom lang attribute missing:\n%s", got)
	}
}

// TestShareCodePageJSONContract locks the wire shape the internal page API must
// produce; the Go field names must not leak, and the shape must round-trip.
func TestShareCodePageJSONContract(t *testing.T) {
	p := ShareCodePage{
		SiteName:  "看剧站",
		Title:     "片单分享",
		Lang:      "zh-Hans",
		Canonical: "/playlists/share-code",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/playlists/share-code"},
			{Lang: "en", Href: "/en/playlists/share-code"},
		},
		Items: []PlaylistCard{{ID: 1, Title: "片单", Sub: "公开", Num: 5, Pic: "/a.jpg"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name":"看剧站"`,
		`"title":"片单分享"`,
		`"lang":"zh-Hans"`,
		`"canonical":"/playlists/share-code"`,
		`"alternates":[{"lang":"zh-Hans","href":"/playlists/share-code"},{"lang":"en","href":"/en/playlists/share-code"}]`,
		`"items":[{"id":1,"title":"片单","sub":"公开","num":5,"pic":"/a.jpg"}]`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key missing %s:\n got: %s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"Title"`, `"Lang"`, `"Canonical"`, `"Alternates"`, `"Items"`, `"PlaylistCard"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back ShareCodePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageHelpers locks the page fallback helpers.
func TestPageHelpers(t *testing.T) {
	if got := (ShareCodePage{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (ShareCodePage{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (ShareCodePage{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (ShareCodePage{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q, want en", got)
	}
	if got := (ShareCodePage{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle empty = %q, want %q", got, DefaultTitle)
	}
	if got := (ShareCodePage{SiteName: "站"}).DocumentTitle(); got != DefaultTitle+" - 站" {
		t.Errorf("DocumentTitle with site = %q, want %q", got, DefaultTitle+" - 站")
	}
	if got := (ShareCodePage{Title: "T", SiteName: "S"}).DocumentTitle(); got != "T - S" {
		t.Errorf("DocumentTitle = %q, want T - S", got)
	}
}

// TestPlaylistCardHelpers locks the card link and cover fallback helpers.
func TestPlaylistCardHelpers(t *testing.T) {
	if got := (PlaylistCard{ID: 42}).Href(); got != "/playlists/42" {
		t.Errorf("Href = %q, want /playlists/42", got)
	}
	if got := (PlaylistCard{}).PicOr(); got != placeholderPoster {
		t.Errorf("PicOr empty = %q, want %q", got, placeholderPoster)
	}
	if got := (PlaylistCard{Pic: "/a.jpg"}).PicOr(); got != "/a.jpg" {
		t.Errorf("PicOr override = %q, want /a.jpg", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("share_code.html").
func TestRenderTemplateName(t *testing.T) {
	if tmpl.Name() != "share_code.html" {
		t.Errorf("template base name = %q, want %q", tmpl.Name(), "share_code.html")
	}
	if tmpl.Lookup("share_code.html") == nil {
		t.Errorf("Lookup(%q) is nil", "share_code.html")
	}
}
