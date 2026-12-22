package userorders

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
		Items: []OrderItem{
			{Code: "20261221001", Status: 1, Price: "10", Points: 100, CreatedAt: "2026-12-21 10:00:00"},
			{Code: "20261221002", Status: 0, Price: "10.5", Points: 0, CreatedAt: "2026-12-21 11:00:00"},
		},
		Total:   2,
		Page:    1,
		PerPage: 20,
	}
}

// TestRenderOrdersNoJSFirstScreen locks the document shell: title, lang, the
// member-left-nav and no <script>.
func TestRenderOrdersNoJSFirstScreen(t *testing.T) {
	got := render(t, samplePage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>充值记录 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/info">我的资料</a>`) {
		t.Errorf("member nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="mac-plog-page-title">在线充值记录</h2>`) {
		t.Errorf("heading missing:\n%s", got)
	}
}

// TestRenderOrdersDocTitleFallback locks the title rule.
func TestRenderOrdersDocTitleFallback(t *testing.T) {
	if got := (Page{Title: "显式标题", SiteName: "默认站"}).DocTitle(); got != "显式标题" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (Page{SiteName: "默认站"}).DocTitle(); got != "充值记录 - 默认站" {
		t.Errorf("fallback title = %q", got)
	}
	if got := (Page{}).DocTitle(); got != "充值记录" {
		t.Errorf("bare title = %q", got)
	}
}

// TestRenderOrdersList locks the paid/unpaid branches and the escaped fields.
func TestRenderOrdersList(t *testing.T) {
	got := render(t, samplePage())

	if !strings.Contains(got, `<span>单号：</span>20261221001`) {
		t.Errorf("order code missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>已支付：</span> ¥10`) || !strings.Contains(got, `<span class="jg-tz">+100</span>`) {
		t.Errorf("paid branch missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>待支付：</span>`) || !strings.Contains(got, `<span class="jg-tz">¥10.5</span>`) {
		t.Errorf("pending branch missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>时间：</span> 2026-12-21 10:00:00`) {
		t.Errorf("created_at missing:\n%s", got)
	}
	// Paid renders 详情, pending renders 支付.
	if !strings.Contains(got, `>详情</a>`) || !strings.Contains(got, `>支付</a>`) {
		t.Errorf("detail/pay actions missing:\n%s", got)
	}
}

// TestRenderOrdersLinkEncoding locks the RFC 3986 percent-encoding of the order
// code in the order-info link.
func TestRenderOrdersLinkEncoding(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items:    []OrderItem{{Code: "a b&c", Status: 0, Price: "10"}},
	})
	if !strings.Contains(got, `href="/user/order-info?code=a%20b%26c"`) {
		t.Errorf("order-info link not percent-encoded:\n%s", got)
	}
}

// TestRenderOrdersEmptyState locks the 暂无内容~~ placeholder.
func TestRenderOrdersEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, `暂无内容~~`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if strings.Contains(got, "order__item") {
		t.Errorf("no order rows in empty state:\n%s", got)
	}
}

// TestRenderOrdersErrorState locks the controlled error state.
func TestRenderOrdersErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: "加载失败，请稍后重试", Items: []OrderItem{{Code: "x", Status: 1}}})
	if !strings.Contains(got, `<div class="no-data mac-orders-error" role="alert">`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `加载失败，请稍后重试`) {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "order__item") || strings.Contains(got, "mac-paging") {
		t.Errorf("list/pager must be suppressed in the error state:\n%s", got)
	}
}

// TestRenderOrdersPager locks the pager math and links.
func TestRenderOrdersPager(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []OrderItem{{Code: "x", Status: 1}}, Total: 45, Page: 2, PerPage: 20})

	if !strings.Contains(got, `href="/user/orders?page=1">首页</a>`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/orders?page=1">上一页</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/orders?page=3">下一页</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/orders?page=3">尾页</a>`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 2 页 / 共 3 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
}

// TestRenderOrdersPagerHidden locks that a single page renders no pager.
func TestRenderOrdersPagerHidden(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []OrderItem{{Code: "x", Status: 1}}, Total: 1, PerPage: 20})
	if strings.Contains(got, "mac-paging") {
		t.Errorf("pager must be absent for a single page:\n%s", got)
	}
}

// TestRenderOrdersEscaping locks context escaping of order code and time.
func TestRenderOrdersEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items:    []OrderItem{{Code: `<b>危险</b>`, Status: 0, Price: "10", CreatedAt: "2026-12-21 & 22"}},
	})
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("order code markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;危险&lt;/b&gt;`) {
		t.Errorf("escaped code missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-21 &amp; 22") {
		t.Errorf("created_at ampersand not escaped:\n%s", got)
	}
}

// TestOrderItemPriceOr locks the price fallback to "0".
func TestOrderItemPriceOr(t *testing.T) {
	if got := (OrderItem{Price: ""}).PriceOr(); got != "0" {
		t.Errorf("empty price = %q", got)
	}
	if got := (OrderItem{Price: "10.5"}).PriceOr(); got != "10.5" {
		t.Errorf("price = %q", got)
	}
}

// TestPageCount locks the page-count ceil math.
func TestPageCount(t *testing.T) {
	if got := (Page{Total: 45, PerPage: 20}).PageCount(); got != 3 {
		t.Errorf("PageCount(45/20) = %d", got)
	}
	if got := (Page{Total: 40, PerPage: 20}).PageCount(); got != 2 {
		t.Errorf("PageCount(40/20) = %d", got)
	}
	if got := (Page{Total: 0}).PageCount(); got != 0 {
		t.Errorf("PageCount(0) = %d", got)
	}
	if got := (Page{Total: 30, PerPage: 0}).PageCount(); got != 2 {
		t.Errorf("PageCount(30/0 default 20) = %d", got)
	}
}
