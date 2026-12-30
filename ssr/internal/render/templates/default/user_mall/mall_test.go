package usermall

import (
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func samplePage() Page {
	return Page{
		SiteName: "默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Points:   "500",
		Items: []Goods{
			{ID: 1, Type: "vip", Name: "7天VIP", Points: 100, Stock: 10},
			{ID: 2, Type: "card", Name: "充值卡", Points: 50, Stock: 0},
		},
		Total: 2, Page: 1, Limit: 20,
	}
}

// TestRenderMallNoJSFirstScreen locks the document shell: title, lang, member
// nav, the points hero and no <script>.
func TestRenderMallNoJSFirstScreen(t *testing.T) {
	got := render(t, samplePage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>金币商城 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/info">我的资料</a>`) {
		t.Errorf("member nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="user-mall__points-value">500</p>`) {
		t.Errorf("points hero missing:\n%s", got)
	}
}

// TestRenderMallDocTitleFallback locks the title rule.
func TestRenderMallDocTitleFallback(t *testing.T) {
	if got := (Page{Title: "显式", SiteName: "站"}).DocTitle(); got != "显式" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (Page{SiteName: "站"}).DocTitle(); got != "金币商城 - 站" {
		t.Errorf("fallback title = %q", got)
	}
	if got := (Page{}).DocTitle(); got != "金币商城" {
		t.Errorf("bare title = %q", got)
	}
}

// TestRenderMallGoods locks the goods grid: type label, name, points, sold-out
// badge, and the exchange hook.
func TestRenderMallGoods(t *testing.T) {
	got := render(t, samplePage())

	if !strings.Contains(got, `<span class="user-mall__card-type">VIP天数</span>`) {
		t.Errorf("vip type label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="user-mall__card-type">充值卡密</span>`) {
		t.Errorf("card type label missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="user-mall__card-name">7天VIP</div>`) {
		t.Errorf("goods name missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="user-mall__card-points-num">100</span>`) {
		t.Errorf("goods points missing:\n%s", got)
	}
	if !strings.Contains(got, `class="user-mall__card-btn is-disabled" disabled>已售罄`) {
		t.Errorf("sold-out badge missing:\n%s", got)
	}
	if !strings.Contains(got, `data-um-exchange data-id="1" data-points="100"`) {
		t.Errorf("exchange hook missing:\n%s", got)
	}
}

// TestRenderMallEmptyState locks the empty placeholder.
func TestRenderMallEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty state missing:\n%s", got)
	}
}

// TestRenderMallErrorState locks the controlled error state.
func TestRenderMallErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: "加载失败", Items: []Goods{{ID: 1, Type: "vip", Name: "x"}}})
	if !strings.Contains(got, "加载失败") {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "user-mall__card") || strings.Contains(got, "user-mall__hero") {
		t.Errorf("content must not render in the error state:\n%s", got)
	}
}

// TestRenderMallPager locks the pager math with the type filter preserved.
func TestRenderMallPager(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []Goods{{ID: 1, Type: "vip", Name: "x"}}, Type: "vip", Total: 45, Page: 2, Limit: 20})
	if !strings.Contains(got, `href="/user/mall?type=vip&amp;page=1">上一页</a>`) {
		t.Errorf("prev link (type preserved) missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/mall?type=vip&amp;page=3">下一页</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 2 页 / 共 3 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
}

// TestRenderMallEscaping locks escaping of the goods name.
func TestRenderMallEscaping(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []Goods{{ID: 1, Type: "vip", Name: "A & <b>B</b>", Points: 1, Stock: 1}}})
	if strings.Contains(got, "<b>B</b>") {
		t.Errorf("goods name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "A &amp; &lt;b&gt;B&lt;/b&gt;") {
		t.Errorf("escaped goods name missing:\n%s", got)
	}
}
