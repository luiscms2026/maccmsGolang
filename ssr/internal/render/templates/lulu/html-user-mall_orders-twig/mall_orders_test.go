package mallorders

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

// TestRenderMallOrdersNoJSFirstScreen asserts the lulu mall-orders first screen
// is a standalone HTML document whose title, SEO metadata and member bar are
// served server-side, without any <script> dependency.
func TestRenderMallOrdersNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <会员中心> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "商城,兑换",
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
	const escaped = "合成 &lt;会员中心&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="商城,兑换">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <会员中心>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderMallOrdersMemberBar locks the v11 _generic/member.twig bar shape:
// the bar renders only the title (no back link and no in-body <h1>, unlike
// _generic/list.twig which renders both).
func TestRenderMallOrdersMemberBar(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<span class="k-page__bar-title">会员中心</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if strings.Contains(got, `k-page__back`) {
		t.Errorf("member shell must not render a back link (list shell does):\n%s", got)
	}
	if strings.Contains(got, `<h1 class="k-page__title">`) {
		t.Errorf("member shell must not render an in-body <h1> (list shell does):\n%s", got)
	}
	if !strings.Contains(got, `<header class="k-page__bar">`) {
		t.Errorf("k-page bar missing:\n%s", got)
	}
}

// TestRenderMallOrdersNoOrderList is the v11-fidelity counter-example: the lulu
// mall_orders stub must NOT render the order list (goods name, status badge,
// points, card no/pwd, VIP days, download quota, remarks or a pager), because
// theme/lulu/html/user/mall_orders.twig ignores the `mall_orders` context
// (UserMall::mallOrders passes it, but _generic/member.twig reads `items`,
// which is undefined for this page) and falls through to the generic member
// empty state (B02 按 v11 现状复现).
func TestRenderMallOrdersNoOrderList(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "会员中心",
		EmptyText: "这里会显示你的会员中心",
	})

	for _, absent := range []string{
		"um-orders-list",
		"um-orders-item",
		"goods_name",
		"卡号",
		"卡密",
		"VIP天数",
		"下载额度",
		"备注",
		"兑换记录",
		"member-page",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu mall_orders stub must not render the order list (%q):\n%s", absent, got)
		}
	}
	if strings.Contains(got, "<ul") {
		t.Errorf("lulu mall_orders stub must not render an order list:\n%s", got)
	}
}

// TestRenderMallOrdersEscapesContent asserts the site name and page title are
// escaped contextually (XSS) — a title/site-name carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderMallOrdersEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜<script>alert(1)</script>视频",
		PageTitle: `<img src=x onerror=alert(1)>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the bar:\n%s", got)
	}
}

// TestRenderMallOrdersEmptyState locks the server-rendered empty member shell:
// the default empty text is "这里会显示你的会员中心" (v11 _generic/member.twig
// "这里会显示你的" ~ title), with no JavaScript.
func TestRenderMallOrdersEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的会员中心</div>`) {
		t.Errorf("empty-member placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty member shell must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMallOrdersEmptyTextFollowsTitle locks the v11 empty_text default:
// it concatenates the fixed prefix with the resolved title, so an overridden
// page title changes the default empty text.
func TestRenderMallOrdersEmptyTextFollowsTitle(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "兑换记录"})

	if !strings.Contains(got, `<span class="k-page__bar-title">兑换记录</span>`) {
		t.Errorf("overridden bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">这里会显示你的兑换记录</div>`) {
		t.Errorf("empty text must follow the overridden title:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的会员中心") {
		t.Errorf("default empty text must not leak when the title is overridden:\n%s", got)
	}
}

// TestRenderMallOrdersEmptyTextOverride locks the custom empty text winning
// over the default.
func TestRenderMallOrdersEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无兑换记录"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无兑换记录</div>`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderMallOrdersErrorState locks the error state: a non-empty Error
// replaces the empty placeholder with a single escaped error notice.
func TestRenderMallOrdersErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: `订单 <b>加载失败</b> & 请重试`})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">订单 &lt;b&gt;加载失败&lt;/b&gt; &amp; 请重试</div>`) {
		t.Errorf("escaped error notice missing:\n%s", got)
	}
	if strings.Contains(got, "<b>加载失败</b>") {
		t.Errorf("error markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "这里会显示你的") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">会员中心</span>`) {
		t.Errorf("error state must still render the member bar:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMallOrdersLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderMallOrdersLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "My account"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
	if !strings.Contains(en, `<span class="k-page__bar-title">My account</span>`) {
		t.Errorf("explicit page title missing:\n%s", en)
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
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "会员中心", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "会员中心", SiteName: "噜噜视频"}, "会员中心 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "会员中心 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "会员中心"}, "会员中心"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderMallOrdersNoCanonical locks the member-center structural guarantee:
// the lulu mall_orders page must never emit a canonical link, hreflang
// alternates or a robots meta (v11 MemberPageController.baseEnvelope() omits
// page.canonical/alternates, and the stub never overrides the base robots meta).
func TestRenderMallOrdersNoCanonical(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`rel="canonical"`,
		`rel="alternate"`,
		`name="robots"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must never be emitted by a member page:\n%s", absent, got)
		}
	}
}

// TestRenderMallOrdersMetadataOmitted locks the v11 lulu member metadata shape:
// with no description/keywords the corresponding tags are absent.
func TestRenderMallOrdersMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`name="description"`,
		`name="keywords"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent when the field is empty:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>会员中心 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu mall_orders page: field names, and that it round-trips
// losslessly. It also asserts the model carries no canonical/alternates/robots
// field (member pages are structurally outside url_rule).
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "会员中心 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "商城,兑换",
		Lang:        "zh-Hans",
		PageTitle:   "会员中心",
		EmptyText:   "这里会显示你的会员中心",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"page_title":"会员中心"`,
		`"empty_text":"这里会显示你的会员中心"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}
	for _, absent := range []string{
		`"canonical"`,
		`"alternates"`,
		`"robots"`,
	} {
		if strings.Contains(string(b), absent) {
			t.Errorf("member model must not carry %s:\n%s", absent, b)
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
// includes templates/lulu/html-user-mall_orders-twig/*.
func TestTemplateName(t *testing.T) {
	if mallOrdersTmpl.Lookup("mall_orders.html") == nil {
		t.Errorf("Lookup(mall_orders.html) is nil")
	}
}
