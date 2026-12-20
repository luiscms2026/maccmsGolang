package usercards

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func renderCards(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

func noScript(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the /user/cards shell is a standalone
// document with the resolved title, the mac-cards-wrap body class, no
// canonical and no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := renderCards(t, Page{
		SiteName: "默认站",
		Title:    CardsTitle("默认站"),
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noScript(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>充值卡记录 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-cards-wrap"`) {
		t.Errorf("body class missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("back-to-member-center link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/orders"`) {
		t.Errorf("在线充值记录 tab link missing:\n%s", got)
	}
}

// TestRenderRedeemForm asserts the redeem form skeleton is server-rendered with
// the card_no/card_pwd inputs, the redeem button and the component hook data
// attributes (aligned with v11 cards.twig).
func TestRenderRedeemForm(t *testing.T) {
	got := renderCards(t, Page{SiteName: "默认站"})

	for _, want := range []string{
		`class="mac-cards-redeem"`,
		`id="fm-card-redeem"`,
		`name="card_no"`,
		`name="card_pwd"`,
		`id="btn_card_redeem"`,
		`value="兑换卡密"`,
		`data-mac-user-cards`,
		`data-api-base="/api"`,
		`data-url-login="/user/login"`,
		`data-placeholder="mall_redeem_card_no_ph"`,
		`data-placeholder="mall_redeem_card_pwd_ph"`,
		`data-value="mall_redeem_card"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("redeem form attribute %q missing:\n%s", want, got)
		}
	}
	// The redeem inputs render empty (no reflected value injection surface).
	if strings.Contains(got, `name="card_no" value=`) || strings.Contains(got, `name="card_pwd" value=`) {
		t.Errorf("redeem inputs must not echo values:\n%s", got)
	}
}

// TestRenderUsedCard asserts a used card renders 已使用, face value 元,
// points 积分 suffix and the used_at time.
func TestRenderUsedCard(t *testing.T) {
	got := renderCards(t, Page{
		SiteName: "默认站",
		Cards: Cards{
			Items: []CardItem{
				{ID: 1, No: "ABC-12345678", Money: "100.00", Points: 5000, UseStatus: 1, UsedAt: "2026-12-20 10:00:00", CreatedAt: "2026-12-01 00:00:00"},
			},
			Page: 1, PerPage: 20, Total: 1,
		},
	})

	if !strings.Contains(got, "ABC-12345678") {
		t.Errorf("card number missing:\n%s", got)
	}
	if !strings.Contains(got, "已使用") {
		t.Errorf("used status missing:\n%s", got)
	}
	if strings.Contains(got, "未使用") {
		t.Errorf("used card must not render 未使用:\n%s", got)
	}
	if !strings.Contains(got, "100.00") || !strings.Contains(got, "元") {
		t.Errorf("face value missing:\n%s", got)
	}
	if !strings.Contains(got, "5000") || !strings.Contains(got, "积分") {
		t.Errorf("points suffix missing:\n%s", got)
	}
	// used_at takes precedence over created_at.
	if !strings.Contains(got, "2026-12-20 10:00:00") {
		t.Errorf("used_at time missing:\n%s", got)
	}
	if strings.Contains(got, "2026-12-01 00:00:00") {
		t.Errorf("created_at must not leak when used_at is set:\n%s", got)
	}
}

// TestRenderUnusedCardNoPoints asserts an unused card renders 未使用, no
// points suffix, and falls back to created_at when used_at is empty.
func TestRenderUnusedCardNoPoints(t *testing.T) {
	got := renderCards(t, Page{
		SiteName: "默认站",
		Cards: Cards{
			Items: []CardItem{
				{ID: 2, No: "", Money: "", Points: 0, UseStatus: 0, UsedAt: "", CreatedAt: "2026-12-01 00:00:00"},
			},
			Page: 1, PerPage: 20, Total: 1,
		},
	})

	if !strings.Contains(got, "未使用") {
		t.Errorf("unused status missing:\n%s", got)
	}
	if strings.Contains(got, "已使用") {
		t.Errorf("unused card must not render 已使用:\n%s", got)
	}
	// money defaults to '0' and no points suffix when points == 0.
	if !strings.Contains(got, "0 ") || !strings.Contains(got, "元") {
		t.Errorf("default face value 0 missing:\n%s", got)
	}
	if strings.Contains(got, "积分") {
		t.Errorf("zero points must not render the points suffix:\n%s", got)
	}
	// used_at empty falls back to created_at.
	if !strings.Contains(got, "2026-12-01 00:00:00") {
		t.Errorf("created_at fallback missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty card list renders 暂无记录 and no
// card item, without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := renderCards(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, "暂无记录") {
		t.Errorf("empty state missing:\n%s", got)
	}
	if strings.Contains(got, "mac-cards-item") {
		t.Errorf("empty list must not render card items:\n%s", got)
	}
	noScript(t, got)
}

// TestRenderPagerMultiPage asserts the member pager (首页/上一页/页码/下一页/尾页)
// renders for a multi-page list and links carry /user/cards?page=N.
func TestRenderPagerMultiPage(t *testing.T) {
	got := renderCards(t, Page{
		SiteName: "默认站",
		Cards: Cards{
			Items: []CardItem{
				{ID: 1, No: "A", Money: "1", UseStatus: 1, CreatedAt: "2026-12-01 00:00:00"},
			},
			Page: 3, PerPage: 20, Total: 100, // 5 pages, current page 3
		},
	})

	for _, want := range []string{
		`data-member-pager`,
		`data-page="3"`,
		`data-pagecount="5"`,
		`href="/user/cards?page=1"`,
		`href="/user/cards?page=2"`,
		`href="/user/cards?page=4"`,
		`href="/user/cards?page=5"`,
		`>首页</a>`,
		`>上一页</a>`,
		`>下一页</a>`,
		`>尾页</a>`,
		`>3/5</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pager element %q missing:\n%s", want, got)
		}
	}
}

// TestRenderPagerSinglePageOmitsPager asserts the pager is omitted for a
// single-page (or empty-total) list, mirroring _pager.twig's pg_count > 1 gate.
func TestRenderPagerSinglePageOmitsPager(t *testing.T) {
	got := renderCards(t, Page{
		SiteName: "默认站",
		Cards: Cards{
			Items: []CardItem{{ID: 1, No: "A", UseStatus: 1}},
			Page:  1, PerPage: 20, Total: 1,
		},
	})

	if strings.Contains(got, "data-member-pager") {
		t.Errorf("single page must omit the member pager:\n%s", got)
	}
	if strings.Contains(got, `href="/user/cards?page=`) {
		t.Errorf("single page must not render pager links:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card numbers, nav labels and times are
// escaped and unsafe URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := renderCards(t, Page{
		SiteName: "默认站",
		Title:    `合成 <充值> "卡" & 记录`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Cards: Cards{
			Items: []CardItem{
				{ID: 1, No: `<img src=x onerror=alert(1)>`, Money: `1<2>&3`, Points: 1, UseStatus: 1, CreatedAt: `2026-12-01 <b>`},
			},
			Page: 1, PerPage: 20, Total: 1,
		},
	})

	const escapedTitle = "合成 &lt;充值&gt; &#34;卡&#34; &amp; 记录"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, `<img src=x onerror=alert(1)>`) {
		t.Errorf("card number markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("escaped card number missing:\n%s", got)
	}
	if strings.Contains(got, "我的 <b>资料</b>") {
		t.Errorf("nav label markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if strings.Contains(got, `2026-12-01 <b>`) {
		t.Errorf("time markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-01 &lt;b&gt;") {
		t.Errorf("escaped time missing:\n%s", got)
	}
}

// TestPagerWindow asserts the _pager.twig five-page window logic.
func TestPagerWindow(t *testing.T) {
	// Page 3 of 100 (many pages): window [1..5].
	c := Cards{Page: 3, PerPage: 20, Total: 2000}
	if got := c.TotalPages(); got != 100 {
		t.Fatalf("TotalPages = %d, want 100", got)
	}
	if got := c.Pages(); !reflect.DeepEqual(got, []int{1, 2, 3, 4, 5}) {
		t.Errorf("Pages(3/100) = %v, want [1 2 3 4 5]", got)
	}

	// Page 99 of 100: window shifts to [96..100] (v11 `_from = _to - 4`
	// re-anchors the five-page window to the right edge).
	c = Cards{Page: 99, PerPage: 20, Total: 2000}
	if got := c.Pages(); !reflect.DeepEqual(got, []int{96, 97, 98, 99, 100}) {
		t.Errorf("Pages(99/100) = %v, want [96..100]", got)
	}

	// Page 2 of 3: window [1..3] (fewer than five pages).
	c = Cards{Page: 2, PerPage: 20, Total: 60}
	if got := c.Pages(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("Pages(2/3) = %v, want [1 2 3]", got)
	}

	// Empty total: no pages.
	c = Cards{Page: 1, PerPage: 20, Total: 0}
	if got := c.Pages(); got != nil {
		t.Errorf("Pages(empty) = %v, want nil", got)
	}
	if c.HasPages() {
		t.Errorf("HasPages(empty) = true, want false")
	}

	// PerPage fallback to DefaultPerPage when zero.
	c = Cards{Page: 1, PerPage: 0, Total: 40}
	if got := c.TotalPages(); got != 2 {
		t.Errorf("TotalPages(PerPage=0) = %d, want 2", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/cards, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站", Title: "充值卡记录 - 默认站", Lang: "zh-Hans",
		Nav: []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Cards: Cards{
			Items: []CardItem{
				{ID: 1, No: "ABC-12345678", Money: "100.00", Points: 5000, UseStatus: 1, SaleStatus: 1, UserID: 7, UsedAt: "2026-12-20 10:00:00", CreatedAt: "2026-12-01 00:00:00"},
			},
			Page: 1, PerPage: 20, Total: 1,
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"充值卡记录 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"cards":{"items":[{"id":1,"no":"ABC-12345678","money":"100.00","points":5000,"use_status":1,"sale_status":1,"user_id":7,"used_at":"2026-12-20 10:00:00","created_at":"2026-12-01 00:00:00"}],"page":1,"per_page":20,"total":1}}`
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

// TestTemplateName locks the lookup name the render entrypoint uses.
func TestTemplateName(t *testing.T) {
	if cardsTmpl.Lookup("cards.html") == nil {
		t.Errorf(`Lookup("cards.html") is nil`)
	}
}

// TestCardsTitle locks the title rule.
func TestCardsTitle(t *testing.T) {
	if got := CardsTitle("默认站"); got != "充值卡记录 - 默认站" {
		t.Errorf("CardsTitle = %q, want 充值卡记录 - 默认站", got)
	}
}
