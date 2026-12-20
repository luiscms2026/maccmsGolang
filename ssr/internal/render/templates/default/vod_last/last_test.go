package vodlast

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p LastPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestLastDocumentShell locks the default theme document shell: a standalone
// HTML document with the default theme language and the mobile viewport meta,
// inherited from the v11 default base layout.
func TestLastDocumentShell(t *testing.T) {
	got := render(t, LastPage{SiteName: "默认站", Title: "最近更新 - 默认站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="last-vod-body"`) {
		t.Errorf("default theme vod/last body class missing:\n%s", got)
	}
}

// TestLastNoJSFirstScreen asserts the page is a standalone document whose
// title, SEO metadata and grouped grid are server-rendered and escaped, with
// no <script> dependency at all.
func TestLastNoJSFirstScreen(t *testing.T) {
	got := render(t, LastPage{
		SiteName:    "默认站",
		Title:       `最近更新 <影片> & 详情 - 默认站`,
		Keywords:    "最近更新,最新影片,最新上映",
		Description: "默认站全站最近更新影片列表",
		Canonical:   "https://example.test/vod/last",
		Robots:      "index,follow",
		Groups: []Group{{
			Type: TypeLink{ID: 1, Name: "电影", En: "dianying"},
			Items: []Item{{
				Item: page.Item{Title: "第一集", URL: "/vod/1.html"},
			}},
		}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "最近更新 &lt;影片&gt; &amp; 详情 - 默认站"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="最近更新,最新影片,最新上映">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="默认站全站最近更新影片列表">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/last"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestLastRendersGroupsEscaped asserts each type group renders its 最新 heading,
// the 更多 link for real categories, the poster direction class, and each item
// card escaped and without JavaScript.
func TestLastRendersGroupsEscaped(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Groups: []Group{
			{
				Type:        TypeLink{ID: 1, Name: "电影 <b>危险</b>", En: "dianying", Href: "/type/dianying.html"},
				PosterClass: "mac-poster--h",
				Items: []Item{
					{Item: page.Item{Title: "第一集 <b>危险</b>", URL: "/vod/1.html"}, Remarks: "更新至12集", Sub: "动作", IsEnd: 1},
					{Item: page.Item{Title: "第二集 & 续集", URL: "/vod/2.html"}},
				},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "电影 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped group name missing:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span>最新</span><span>电影 &lt;b&gt;危险&lt;/b&gt;</span>`) {
		t.Errorf("group 最新 heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="pc_more" href="/type/dianying.html"`) {
		t.Errorf("group 更多 link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-vod-type-group box latest-tab-box mac-poster--h"`) {
		t.Errorf("poster direction class not honored:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist vodlist_wi last-vod-grid mac-vod-type-group__grid"`) {
		t.Errorf("default theme grouped grid class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="pic_text">更新至12集</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "已完结") {
		t.Errorf("ended serial badge missing:\n%s", got)
	}
	if !strings.Contains(got, "连载中") {
		t.Errorf("ongoing serial badge missing:\n%s", got)
	}
}

// TestLastCardHrefFallback asserts the card link derives the factory-default
// url_vod address from ID when the API-supplied URL is empty, matching v11
// vod_box mid=1.
func TestLastCardHrefFallback(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Groups: []Group{{
			Type: TypeLink{ID: 1, Name: "电影", En: "dianying"},
			Items: []Item{
				{Item: page.Item{Title: "带链接", URL: "/play/9/1/1.html"}},
				{Item: page.Item{Title: "无链接"}, ID: 42},
			},
		}},
	})

	if !strings.Contains(got, `href="/play/9/1/1.html"`) {
		t.Errorf("resolved card link not honored:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/42.html"`) {
		t.Errorf("factory-default url_vod fallback missing:\n%s", got)
	}
}

// TestLastTypeMoreLinkOnlyForRealTypes asserts the 更多 link renders only for
// real categories (type id > 0), not the full-site fallback row (id = 0).
func TestLastTypeMoreLinkOnlyForRealTypes(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Groups: []Group{
			{Type: TypeLink{ID: 0, Name: "全站"}},
			{Type: TypeLink{ID: 1, Name: "电影", En: "dianying"}},
		},
	})

	if !strings.Contains(got, `class="pc_more"`) {
		t.Errorf("real category 更多 link missing:\n%s", got)
	}
	if strings.Count(got, `class="pc_more"`) != 1 {
		t.Errorf("full-site fallback row (id=0) must not render a 更多 link, got %d:\n%s",
			strings.Count(got, `class="pc_more"`), got)
	}
}

// TestLastEmptyState asserts the server-rendered empty placeholder appears when
// the page has no groups and no error, still without JavaScript.
func TestLastEmptyState(t *testing.T) {
	got := render(t, LastPage{SiteName: "默认站", Title: "最近更新 - 默认站"})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("empty grid must not render any item:\n%s", got)
	}
	if strings.Contains(got, "mac-vod-grouped-sections") {
		t.Errorf("empty grid must not render the grouped sections container:\n%s", got)
	}
}

// TestLastErrorState asserts the error state renders the failure message
// instead of the empty placeholder or any group, still without JavaScript.
func TestLastErrorState(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Error:    "加载失败，请稍后重试",
		Groups: []Group{{
			Type:  TypeLink{ID: 1, Name: "电影", En: "dianying"},
			Items: []Item{{Item: page.Item{Title: "第一集", URL: "/vod/1.html"}}},
		}},
	})

	if !strings.Contains(got, `class="mac-catalog-show__error"`) {
		t.Errorf("error state container missing:\n%s", got)
	}
	if !strings.Contains(got, "加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容~~") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("error state must not render any item:\n%s", got)
	}
	if strings.Contains(got, "mac-vod-grouped-sections") {
		t.Errorf("error state must not render the grouped sections container:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestLastLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestLastLinkEscaping(t *testing.T) {
	got := render(t, LastPage{
		SiteName:  "默认站",
		Title:     "最近更新 - 默认站",
		Canonical: "https://example.test/vod/last?a=1&b=2",
		Groups: []Group{{
			Type: TypeLink{ID: 1, Name: "电影", En: "dianying"},
			Items: []Item{
				{Item: page.Item{Title: "带参数", URL: "/vod/1?x=1&y=2"}},
				{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}},
			},
		}},
	})

	if !strings.Contains(got, `href="https://example.test/vod/last?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestLastPosterClassDefault asserts the cover direction class defaults to
// mac-poster--v when the model does not carry one (v11 poster_type_slot
// fallback).
func TestLastPosterClassDefault(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Groups:   []Group{{Type: TypeLink{ID: 1, Name: "电影", En: "dianying"}}},
	})

	if !strings.Contains(got, `latest-tab-box mac-poster--v`) {
		t.Errorf("default poster direction class missing:\n%s", got)
	}
}

// TestLastSubtitleFallback asserts the card subtitle falls back sub → remarks
// → 暂无, matching v11 vod_box cover_sub line.
func TestLastSubtitleFallback(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Groups: []Group{{
			Type: TypeLink{ID: 1, Name: "电影", En: "dianying"},
			Items: []Item{
				{Item: page.Item{Title: "甲", URL: "/vod/1.html"}, Sub: "动作"},
				{Item: page.Item{Title: "乙", URL: "/vod/2.html"}, Remarks: "更新至12集"},
				{Item: page.Item{Title: "丙", URL: "/vod/3.html"}},
			},
		}},
	})

	if !strings.Contains(got, `class="vodlist_sub">动作</p>`) {
		t.Errorf("sub subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_sub">更新至12集</p>`) {
		t.Errorf("remarks subtitle fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_sub">暂无</p>`) {
		t.Errorf("暂无 subtitle fallback missing:\n%s", got)
	}
}

// TestLastAlternates asserts hreflang alternates render server-side and escaped.
func TestLastAlternates(t *testing.T) {
	got := render(t, LastPage{
		SiteName: "默认站",
		Title:    "最近更新 - 默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/vod/last"},
			{Lang: "en", Href: "/en/vod/last"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/last">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod/last">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestLastTemplateName locks the lookup name: ParseFS names the template by its
// base name ("last.html"), which is the exact value the page API must put in
// the template name once the render embed glob includes templates/default/
// vod_last/*. A rename here breaks the lookup.
func TestLastTemplateName(t *testing.T) {
	if lastTmpl.Name() != "last.html" {
		t.Errorf("template base name = %q, want %q", lastTmpl.Name(), "last.html")
	}
	if lastTmpl.Lookup("last.html") == nil {
		t.Errorf("Lookup(%q) is nil", "last.html")
	}
}

// TestLastPageJSONContract locks the wire shape the internal page API must
// produce for the default theme /vod/last page: exact field names, declaration
// order and the reused page.Item list shape.
func TestLastPageJSONContract(t *testing.T) {
	p := LastPage{
		SiteName:    "默认站",
		Title:       "最近更新 - 默认站",
		Keywords:    "最近更新,最新影片,最新上映",
		Description: "默认站全站最近更新影片列表",
		Canonical:   "/vod/last",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/last"}},
		Groups: []Group{{
			Type:        TypeLink{ID: 1, Name: "电影", En: "dianying", Href: "/type/dianying.html"},
			PosterClass: "mac-poster--v",
			PosterStyle: "--tpl-poster-v-ratio:2/3",
			Items: []Item{{
				Item:    page.Item{Title: "第一集", URL: "/vod/1.html"},
				Pic:     "/img/1.jpg",
				Remarks: "更新至12集",
				Sub:     "动作",
				IsEnd:   1,
			}},
		}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"最近更新 - 默认站","keywords":"最近更新,最新影片,最新上映","description":"默认站全站最近更新影片列表","canonical":"/vod/last","robots":"index,follow","lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"/vod/last"}],"groups":[{"type":{"id":1,"name":"电影","en":"dianying","href":"/type/dianying.html"},"poster_class":"mac-poster--v","poster_style":"--tpl-poster-v-ratio:2/3","items":[{"title":"第一集","url":"/vod/1.html","pic":"/img/1.jpg","remarks":"更新至12集","sub":"动作","is_end":1}]}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back LastPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
