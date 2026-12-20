package reward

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

// TestRenderRewardNoJSFirstScreen asserts the lulu /user/reward first screen is
// a standalone HTML document whose title, SEO metadata and title bar are served
// server-side, without any <script> dependency.
func TestRenderRewardNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <奖励> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,剧集",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	const escaped = "合成 &lt;奖励&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">奖励</span>`) {
		t.Errorf("title bar heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的奖励</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <奖励>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderRewardEscapesContent asserts the site name and page title are
// escaped contextually (XSS) — a title/site-name carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderRewardEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜<script>alert(1)</script>视频",
		PageTitle: `<img src=x onerror=alert(1)>`,
		EmptyText: `<svg onload=alert(2)>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<svg") {
		t.Errorf("empty text with <svg> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the title bar:\n%s", got)
	}
	if !strings.Contains(got, `&lt;svg onload=alert(2)&gt;`) {
		t.Errorf("escaped empty text missing:\n%s", got)
	}
}

// TestRenderRewardEmptyState locks the server-rendered empty reward: the title
// bar plus the "这里会显示你的奖励" placeholder, with no JavaScript. This is
// the exact v11 output — the lulu reward stub never renders the invitees list.
func TestRenderRewardEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<span class="k-page__bar-title">奖励</span>`) {
		t.Errorf("reward title bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的奖励</div>`) {
		t.Errorf("reward empty-state placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>奖励 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty reward must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRewardEmptyTextOverride locks the custom empty text winning over
// the default.
func TestRenderRewardEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无下线奖励"})

	if !strings.Contains(got, "暂无下线奖励") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的奖励") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderRewardErrorState locks the error state: a non-empty Error replaces
// the empty placeholder with a single escaped error notice.
func TestRenderRewardErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: `下线数据 <b>加载失败</b> & 请重试`})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">下线数据 &lt;b&gt;加载失败&lt;/b&gt; &amp; 请重试</div>`) {
		t.Errorf("escaped error notice missing:\n%s", got)
	}
	if strings.Contains(got, "<b>加载失败</b>") {
		t.Errorf("error markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的奖励") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">奖励</span>`) {
		t.Errorf("error state must still render the title bar:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRewardLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderRewardLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Rewards"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestDocumentTitle locks the <title> composition rule (v11 member.twig title
// block: "{page_title} - {_doc_site}").
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "奖励", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "奖励", SiteName: "噜噜视频"}, "奖励 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "奖励 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "奖励"}, "奖励"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderRewardMetadataOmitted locks the v11 lulu member-page metadata
// shape: with no description/keywords the corresponding tags are absent, and
// canonical/robots/alternates can never appear (member pages structurally
// exclude them — 08-member.md E + G08).
func TestRenderRewardMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`name="description"`,
		`name="keywords"`,
		`rel="canonical"`,
		`name="robots"`,
		`rel="alternate"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent when the field is empty:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>奖励 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestRenderRewardNoBackLink locks the member shell bar shape: unlike
// _generic/list.twig (which has a back-to-home link and an <h1> heading), the
// lulu member shell has neither — just the title span.
func TestRenderRewardNoBackLink(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, "k-page__back") {
		t.Errorf("member shell must not render a back link:\n%s", got)
	}
	if strings.Contains(got, `class="k-page__title"`) {
		t.Errorf("member shell must not render an <h1> heading:\n%s", got)
	}
	if !strings.Contains(got, `<header class="k-page__bar">`) {
		t.Errorf("member shell title bar missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu reward page: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "奖励 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "电影,剧集",
		Lang:        "zh-Hans",
		PageTitle:   "奖励",
		EmptyText:   "这里会显示你的奖励",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"description":"示例描述"`,
		`"page_title":"奖励"`,
		`"empty_text":"这里会显示你的奖励"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty).
	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-user-reward-twig/*.
func TestTemplateName(t *testing.T) {
	if rewardTmpl.Lookup("reward.html") == nil {
		t.Errorf("Lookup(reward.html) is nil")
	}
}

// TestRenderRewardIgnoresInviteesData locks the v11 lulu stub faithfulness: the
// downline-user list and level the server passes into the theme context
// (`invitees`/`level`) are NOT rendered — the lulu reward stub falls through to
// the empty generic member shell. This is a negative test asserting that a
// reward page with data still renders the placeholder, not a table or a card
// grid.
func TestRenderRewardIgnoresInviteesData(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
	})

	// The render model has no invitees/level fields at all, so any downline
	// data supplied by the caller can only leak through SiteName/Title/
	// Description/Keywords/etc. Here we assert the placeholder shell is what
	// renders: no downline table markers, no member names, no level tabs.
	for _, absent := range []string{
		"data-reward-uid",
		"data-reward-level",
		"data-mac-reward",
		"一级会员",
		"二级会员",
		"三级会员",
		"推荐记录",
		"下线",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("invitees data leaked into the placeholder shell (%q):\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的奖励</div>`) {
		t.Errorf("placeholder empty state missing:\n%s", got)
	}
}
