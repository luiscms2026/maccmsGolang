package usermallorders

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
		Nav:      []page.Item{{Title: "金币商城", URL: "/user/mall"}},
		Items: []OrderItem{
			{ID: 1, GoodsName: "7天VIP", GoodsType: "vip", Status: 1, Points: 100, CreatedAt: "2026-12-21", Delivery: Delivery{Days: "7"}},
			{ID: 2, GoodsName: "充值卡", GoodsType: "card", Status: 0, Points: 50, Delivery: Delivery{CardNo: "CARD1", CardPwd: "PWD1"}},
			{ID: 3, GoodsName: "下载额度", GoodsType: "download_quota", Status: 2, Points: 30, Delivery: Delivery{Quota: "10"}, Remarks: "备注"},
		},
		Page: 1, PageCount: 1,
	}
}

// TestRenderOrdersNoJSFirstScreen locks the document shell and order list.
func TestRenderOrdersNoJSFirstScreen(t *testing.T) {
	got := render(t, samplePage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>兑换记录 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="user-mall__page-title">兑换记录</h2>`) {
		t.Errorf("heading missing:\n%s", got)
	}
}

// TestRenderOrdersList locks the status branches and delivery fields.
func TestRenderOrdersList(t *testing.T) {
	got := render(t, samplePage())

	if !strings.Contains(got, `<span class="um-orders-item__status is-ok">成功</span>`) {
		t.Errorf("success status missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="um-orders-item__status is-pending">处理中</span>`) {
		t.Errorf("pending status missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="um-orders-item__status is-fail">失败</span>`) {
		t.Errorf("fail status missing:\n%s", got)
	}
	if !strings.Contains(got, `<div>VIP天数 · -100 金币</div>`) {
		t.Errorf("vip type/points missing:\n%s", got)
	}
	if !strings.Contains(got, `<div>VIP天数：7</div>`) {
		t.Errorf("vip days delivery missing:\n%s", got)
	}
	if !strings.Contains(got, `卡号：CARD1`) || !strings.Contains(got, `密码：PWD1`) {
		t.Errorf("card delivery missing:\n%s", got)
	}
	if !strings.Contains(got, `<div>下载额度：10</div>`) {
		t.Errorf("quota delivery missing:\n%s", got)
	}
	if !strings.Contains(got, `备注：备注`) {
		t.Errorf("remarks missing:\n%s", got)
	}
}

// TestRenderOrdersEmptyState locks the empty placeholder.
func TestRenderOrdersEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty state missing:\n%s", got)
	}
}

// TestRenderOrdersErrorState locks the controlled error state.
func TestRenderOrdersErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: "加载失败", Items: []OrderItem{{ID: 1, GoodsName: "x"}}})
	if !strings.Contains(got, "加载失败") {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "um-orders-item") {
		t.Errorf("order list must be suppressed in the error state:\n%s", got)
	}
}

// TestRenderOrdersPager locks the pager.
func TestRenderOrdersPager(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []OrderItem{{ID: 1, GoodsName: "x"}}, Page: 2, PageCount: 3})
	if !strings.Contains(got, `href="/user/mall-orders?page=1">上一页</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/mall-orders?page=3">下一页</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
}

// TestRenderOrdersEscaping locks escaping of goods name and remarks.
func TestRenderOrdersEscaping(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Items: []OrderItem{{ID: 1, GoodsName: "A & <b>B</b>", GoodsType: "vip", Status: 1, Remarks: "r & s"}}})
	if strings.Contains(got, "<b>B</b>") {
		t.Errorf("goods name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "A &amp; &lt;b&gt;B&lt;/b&gt;") {
		t.Errorf("escaped goods name missing:\n%s", got)
	}
	if !strings.Contains(got, "r &amp; s") {
		t.Errorf("remarks ampersand not escaped:\n%s", got)
	}
}
