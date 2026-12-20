package usernotify

import (
	"encoding/json"
	"reflect"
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

// fullPage returns a populated notify page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Description: "合成站点描述",
		Keywords:    "通知,消息",
		Lang:        "zh-Hans",
		Items: []NotifyItem{
			{Title: "系统维护通知", Content: "今晚 23:00 系统维护。", CreatedAt: "2026-12-20 10:00:00"},
			{Title: "充值成功", Content: "您已成功充值 100 金币。", Time: "2026-12-19 08:30:00"},
		},
	}
}

func TestRenderNotifyNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-notify">`) {
		t.Errorf("k-page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link missing:\n%s", got)
	}
	// chevronL icon at size 18 (v11 notify.twig `icon.twig with {name:'chevronL', size:18}`).
	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>`) {
		t.Errorf("chevronL back icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">站内通知</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
}

func TestRenderNotifyMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>站内通知 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成站点描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="通知,消息">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	// Member pages never emit canonical (08-member.md E + G08).
	if strings.Contains(got, "canonical") {
		t.Errorf("member page must not emit a canonical link:\n%s", got)
	}
	// Member pages render no robots meta.
	if strings.Contains(got, "robots") {
		t.Errorf("member page must not emit a robots meta:\n%s", got)
	}
	// The notify page has no vod/art/… item, so no social cards / JSON-LD.
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") || strings.Contains(got, "application/ld+json") {
		t.Errorf("notify page must not emit social cards / JSON-LD:\n%s", got)
	}
}

func TestRenderNotifyList(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<ul class="k-notify__list">`) {
		t.Errorf("notify list missing:\n%s", got)
	}
	for _, want := range []string{
		`<li class="k-notify__item">`,
		`<strong>系统维护通知</strong>`,
		`<p>今晚 23:00 系统维护。</p>`,
		`<time>2026-12-20 10:00:00</time>`,
		`<strong>充值成功</strong>`,
		`<p>您已成功充值 100 金币。</p>`,
		`<time>2026-12-19 08:30:00</time>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notify item %q missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "k-notify__empty") {
		t.Errorf("non-empty list must not render the empty state:\n%s", got)
	}
}

func TestRenderNotifyEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="k-notify__empty">`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-notify__empty-title">暂无新通知</p>`) {
		t.Errorf("empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-notify__empty-desc">系统消息与活动提醒会显示在这里。</p>`) {
		t.Errorf("empty description missing:\n%s", got)
	}
	// bell icon at size 28 (v11 notify.twig `icon.twig with {name:'bell', size:28}`).
	if !strings.Contains(got, `width="28" height="28"`) {
		t.Errorf("bell empty icon missing:\n%s", got)
	}
	if strings.Contains(got, `<ul class="k-notify__list">`) {
		t.Errorf("empty list must not render a <ul>:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderNotifyTitleFallbacks(t *testing.T) {
	p := Page{
		SiteName: "噜噜视频",
		Items: []NotifyItem{
			{Title: "标题"},
			{Name: "备用标题"},
			{},
		},
	}
	got := render(t, p)

	for _, want := range []string{
		`<strong>标题</strong>`,
		`<strong>备用标题</strong>`,
		`<strong>通知</strong>`, // untitled fallback
	} {
		if !strings.Contains(got, want) {
			t.Errorf("title fallback %q missing:\n%s", want, got)
		}
	}
}

func TestRenderNotifyContentTimeFallbacks(t *testing.T) {
	p := Page{
		SiteName: "噜噜视频",
		Items: []NotifyItem{
			{Title: "A", Content: "正文", CreatedAt: "2026-12-20 10:00:00"},
			{Title: "B", Body: "备用正文", Time: "昨天"},
			{Title: "C"}, // no content, no time
		},
	}
	got := render(t, p)

	if !strings.Contains(got, `<p>正文</p>`) {
		t.Errorf("content fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<time>2026-12-20 10:00:00</time>`) {
		t.Errorf("created_at fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>备用正文</p>`) {
		t.Errorf("body fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<time>昨天</time>`) {
		t.Errorf("time fallback missing:\n%s", got)
	}
	// Item C: no content and no time → neither <p> nor <time> is emitted.
	// The list has exactly two <p> and two <time> for A and B.
	if gotCount := strings.Count(got, "<p>"); gotCount != 2 {
		t.Errorf("expected 2 <p> elements, got %d:\n%s", gotCount, got)
	}
	if gotCount := strings.Count(got, "<time>"); gotCount != 2 {
		t.Errorf("expected 2 <time> elements, got %d:\n%s", gotCount, got)
	}
}

func TestRenderNotifyEscapes(t *testing.T) {
	const evil = `合成 <通知> "标题" & 正文`
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []NotifyItem{{
			Title:   evil,
			Content: evil,
			Time:    evil,
		}},
	})

	const escaped = "合成 &lt;通知&gt; &#34;标题&#34; &amp; 正文"
	if !strings.Contains(got, "<strong>"+escaped+"</strong>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, "<p>"+escaped+"</p>") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if !strings.Contains(got, "<time>"+escaped+"</time>") {
		t.Errorf("escaped time missing:\n%s", got)
	}
	if strings.Contains(got, "<通知>") {
		t.Errorf("raw markup in item fields was not escaped:\n%s", got)
	}
}

func TestNotifyHelpers(t *testing.T) {
	p := fullPage()

	if got, want := p.Heading(), "站内通知"; got != want {
		t.Errorf("Heading() = %q, want %q", got, want)
	}
	if got, want := p.DocTitle(), "站内通知 - 噜噜视频"; got != want {
		t.Errorf("DocTitle() = %q, want %q", got, want)
	}
	if got, want := p.LangOr(), "zh-Hans"; got != want {
		t.Errorf("LangOr() = %q, want %q", got, want)
	}
	if got, want := p.BackLabel(), "返回"; got != want {
		t.Errorf("BackLabel() = %q, want %q", got, want)
	}
	if got, want := p.EmptyTitle(), "暂无新通知"; got != want {
		t.Errorf("EmptyTitle() = %q, want %q", got, want)
	}
	if got, want := p.EmptyDesc(), "系统消息与活动提醒会显示在这里。"; got != want {
		t.Errorf("EmptyDesc() = %q, want %q", got, want)
	}

	it := p.Items[0]
	if got, want := it.ItemTitle(), "系统维护通知"; got != want {
		t.Errorf("ItemTitle() = %q, want %q", got, want)
	}
	if got, want := it.ItemContent(), "今晚 23:00 系统维护。"; got != want {
		t.Errorf("ItemContent() = %q, want %q", got, want)
	}
	if got, want := it.ItemTime(), "2026-12-20 10:00:00"; got != want {
		t.Errorf("ItemTime() = %q, want %q", got, want)
	}
	if !it.HasContent() || !it.HasTime() {
		t.Errorf("populated item must report content and time")
	}
}

func TestNotifyHelperFallbacks(t *testing.T) {
	if got, want := (NotifyItem{}).ItemTitle(), "通知"; got != want {
		t.Errorf("empty ItemTitle() = %q, want %q", got, want)
	}
	if got, want := (NotifyItem{Name: "N"}).ItemTitle(), "N"; got != want {
		t.Errorf("name-only ItemTitle() = %q, want %q", got, want)
	}
	if got, want := (NotifyItem{}).ItemContent(), ""; got != want {
		t.Errorf("empty ItemContent() = %q, want %q", got, want)
	}
	if got, want := (NotifyItem{Body: "B"}).ItemContent(), "B"; got != want {
		t.Errorf("body-only ItemContent() = %q, want %q", got, want)
	}
	if got, want := (NotifyItem{}).ItemTime(), ""; got != want {
		t.Errorf("empty ItemTime() = %q, want %q", got, want)
	}
	if got, want := (NotifyItem{CreatedAt: "T"}).ItemTime(), "T"; got != want {
		t.Errorf("created_at-only ItemTime() = %q, want %q", got, want)
	}
	if (NotifyItem{}).HasContent() || (NotifyItem{}).HasTime() {
		t.Errorf("empty item must report no content and no time")
	}
}

func TestNotifyDocTitleEmptySite(t *testing.T) {
	// v11 block title always emits the " - " separator, even without a site name.
	if got, want := (Page{}).DocTitle(), "站内通知 - "; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
	if got, want := (Page{PageTitle: "消息中心"}).DocTitle(), "消息中心 - "; got != want {
		t.Errorf("DocTitle() custom empty-site = %q, want %q", got, want)
	}
}

func TestNotifyLangDefault(t *testing.T) {
	if got, want := (Page{}).LangOr(), "zh-Hans"; got != want {
		t.Errorf("LangOr() empty = %q, want %q", got, want)
	}
	if got, want := (Page{Lang: "en"}).LangOr(), "en"; got != want {
		t.Errorf("LangOr() en = %q, want %q", got, want)
	}
	got := render(t, Page{})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default html lang missing:\n%s", got)
	}
}

func TestNotifyJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","description":"合成站点描述","keywords":"通知,消息","lang":"zh-Hans","items":[{"title":"系统维护通知","content":"今晚 23:00 系统维护。","created_at":"2026-12-20 10:00:00"},{"title":"充值成功","content":"您已成功充值 100 金币。","time":"2026-12-19 08:30:00"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestNotifyJSONOmittedWhenEmpty(t *testing.T) {
	p := Page{SiteName: "噜噜视频", Items: []NotifyItem{{Title: "标题"}}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"description"`, `"keywords"`, `"lang"`, `"page_title"`, `"name"`, `"content"`, `"body"`, `"time"`, `"created_at"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
