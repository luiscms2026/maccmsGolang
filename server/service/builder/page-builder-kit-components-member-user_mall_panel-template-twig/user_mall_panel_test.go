package usermallpanel

import (
	"bytes"
	"strings"
	"testing"
)

// helpers ---------------------------------------------------------------------

func renderCfg(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// schema / metadata -----------------------------------------------------------

func TestSchemaEmpty(t *testing.T) {
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema() = %v, want empty (component.json props = {})", s)
	}
	p := DefaultProps()
	if p != (Props{}) {
		t.Fatalf("DefaultProps() = %+v, want empty Props", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if got := p.Normalize(); got != p {
		t.Fatalf("Normalize() = %+v, want identity", got)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "user_mall_panel" {
		t.Fatalf("ID = %q, want user_mall_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_mall_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PageTypes) != 1 || m.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.PageTypes)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Requires)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0", len(m.Props))
	}
}

// type label derivation (unit) -------------------------------------------------

func TestTypeLabelOf(t *testing.T) {
	cases := []struct {
		typ  string
		text string
		lang string
	}{
		{"vip", "VIP天数", "mall_type_vip"},
		{"card", "充值卡密", "mall_type_card"},
		{"download_quota", "下载额度", "mall_type_download_quota"},
		{"custom", "custom", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		text, lang := typeLabelOf(c.typ)
		if text != c.text || lang != c.lang {
			t.Errorf("typeLabelOf(%q) = (%q, %q), want (%q, %q)",
				c.typ, text, lang, c.text, c.lang)
		}
	}
}

// render: shell + data attributes ---------------------------------------------

func TestRenderShellDataAttrs(t *testing.T) {
	cfg := Config{
		UserPoints: 1200,
		Type:       "vip",
		Page:       "3",
		Limit:      30,
		Paging:     Paging{PageTotal: 5},
		URLs: URLs{
			Exchange: "/user/ajax_mall_exchange",
			Goods:    "/user/ajax_mall_goods",
			Orders:   "/user/ajax_mall_orders",
			Checkin:  "/user/checkin",
			Buy:      "/user/buy",
			Upgrade:  "/user/upgrade",
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="user-mall" data-component="user_mall_panel" data-mac-user-mall`,
		`data-user-points="1200"`,
		`data-type="vip"`,
		`data-page="3"`,
		`data-pagecount="5"`,
		`data-limit="30"`,
		`data-exchange-url="/user/ajax_mall_exchange"`,
		`data-goods-url="/user/ajax_mall_goods"`,
		`data-orders-url="/user/ajax_mall_orders"`,
		`data-checkin-url="/user/checkin"`,
		`data-buy-url="/user/buy"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("shell output missing %q:\n%s", want, out)
		}
	}
	// header / hero links carry the resolved URLs.
	for _, want := range []string{
		`data-lang="string_mall">金币商城</h2>`,
		`class="user-mall__action-btn user-mall__action-btn--ghost" href="/user/checkin"`,
		`class="user-mall__action-btn" href="/user/upgrade"`,
		`data-um-points-value>1200</p>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("shell output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderShellDefaults(t *testing.T) {
	out := renderCfg(t, Config{})
	// param.page|default('1'), param.limit|default(20),
	// paging.page_total|default(1), user.user_points|default(0).
	for _, want := range []string{
		`data-user-points="0"`,
		`data-type=""`,
		`data-page="1"`,
		`data-pagecount="1"`,
		`data-limit="20"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default shell output missing %q:\n%s", want, out)
		}
	}
}

// render: tabs ----------------------------------------------------------------

func TestRenderTabActiveState(t *testing.T) {
	cases := []struct {
		typ    string
		active string // data-um-tab value that must be active
	}{
		{"", ""},
		{"vip", "vip"},
		{"card", "card"},
		{"download_quota", "download_quota"},
	}
	for _, c := range cases {
		t.Run(c.typ, func(t *testing.T) {
			out := renderCfg(t, Config{Type: c.typ})
			// Every tab must render; the active one carries class="active"
			// aria-selected="true".
			for _, tab := range []string{"", "vip", "card", "download_quota"} {
				if !strings.Contains(out, `data-um-tab="`+tab+`"`) {
					t.Errorf("tab data-um-tab=%q missing:\n%s", tab, out)
				}
			}
			needle := `data-um-tab="` + c.active + `" class="active" aria-selected="true"`
			if !strings.Contains(out, needle) {
				t.Errorf("active tab %q not marked active:\n%s", c.active, out)
			}
			// The inactive tabs are aria-selected="false".
			if got := strings.Count(out, `aria-selected="false"`); got != 3 {
				t.Errorf("aria-selected=false count = %d, want 3:\n%s", got, out)
			}
			if got := strings.Count(out, `aria-selected="true"`); got != 1 {
				t.Errorf("aria-selected=true count = %d, want 1:\n%s", got, out)
			}
		})
	}
}

// render: goods ---------------------------------------------------------------

func TestRenderGoodsTypes(t *testing.T) {
	cfg := Config{
		Goods: []Goods{
			{ID: 1, Name: "月卡", Type: "vip", Points: 500, Stock: 3},
			{ID: 2, Name: "充值卡", Type: "card", Points: 100, Stock: 1},
			{ID: 3, Name: "下载包", Type: "download_quota", Points: 200, Stock: 5},
			{ID: 4, Name: "自定义", Type: "custom_type", Points: 10, Stock: 1},
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="user-mall__card user-mall__card--vip"`,
		`class="user-mall__card-type" data-lang="mall_type_vip">VIP天数</span>`,
		`class="user-mall__card user-mall__card--card"`,
		`class="user-mall__card-type" data-lang="mall_type_card">充值卡密</span>`,
		`class="user-mall__card user-mall__card--download_quota"`,
		`class="user-mall__card-type" data-lang="mall_type_download_quota">下载额度</span>`,
		// unknown type: raw text, no data-lang.
		`class="user-mall__card user-mall__card--custom_type"`,
		`<span class="user-mall__card-type">custom_type</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("goods output missing %q:\n%s", want, out)
		}
	}
	// Exchange button data contract.
	for _, want := range []string{
		`data-um-exchange`,
		`data-id="1"`,
		`data-name="月卡"`,
		`data-type="vip"`,
		`data-points="500"`,
		`data-stock="3"`,
		`data-lang="mall_exchange">兑换</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("exchange button missing %q:\n%s", want, out)
		}
	}
	// Points unit label.
	if !strings.Contains(out, `data-lang="mall_points_unit">金币</span>`) {
		t.Errorf("points unit label missing:\n%s", out)
	}
	// With goods present, the empty state is hidden and no sold-out buttons.
	if !strings.Contains(out, `class="user-mall__empty" data-um-empty hidden>`) {
		t.Errorf("empty state must be hidden when goods exist:\n%s", out)
	}
	if strings.Contains(out, "is-soldout") || strings.Contains(out, "mall_sold_out") {
		t.Errorf("no sold-out cards expected here:\n%s", out)
	}
}

func TestRenderSoldOutGoods(t *testing.T) {
	cfg := Config{
		Goods: []Goods{
			{ID: 9, Name: "已售罄", Type: "vip", Points: 100, Stock: 0},
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="user-mall__card user-mall__card--vip is-soldout"`,
		`class="user-mall__card-btn is-disabled" disabled data-lang="mall_sold_out">已售罄</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sold-out output missing %q:\n%s", want, out)
		}
	}
	// A sold-out card must not expose the exchange data contract.
	if strings.Contains(out, "data-um-exchange") {
		t.Errorf("sold-out card must not render data-um-exchange:\n%s", out)
	}
}

// render: empty state ----------------------------------------------------------

func TestRenderEmptyGoods(t *testing.T) {
	out := renderCfg(t, Config{})
	if !strings.Contains(out, `<div class="user-mall__empty" data-um-empty>`) {
		t.Errorf("empty state must be visible when no goods:\n%s", out)
	}
	if !strings.Contains(out, `data-lang="mall_empty_goods">暂无商品</p>`) {
		t.Errorf("empty state text missing:\n%s", out)
	}
	if strings.Contains(out, "user-mall__card ") {
		t.Errorf("no goods must not render cards:\n%s", out)
	}
}

// render: paging ---------------------------------------------------------------

func TestRenderPaging(t *testing.T) {
	cfg := Config{
		Goods: []Goods{{ID: 1, Name: "a", Type: "vip", Points: 1, Stock: 1}},
		Paging: Paging{
			PageTotal: 10, PageCurrent: 2, PagePrev: 1, PageNext: 3,
			PageNum: []int{1, 2, 3, 4, 5},
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="member-page" data-um-goods-pager`,
		`<ul class="page text-center cleafix">`,
		`data-um-goods-page="1" data-lang="string_home">首页</a>`,
		`data-um-goods-page="1" data-lang="string_syy">上一页</a>`,
		`data-um-goods-page="3" data-lang="string_xyy">下一页</a>`,
		`data-um-goods-page="10" data-lang="string_last_page">尾页</a>`,
		`class="hidden-xs active"><a href="javascript:;" data-um-goods-page="2">2</a></li>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("paging output missing %q:\n%s", want, out)
		}
	}
	// page 2 is not first/last, so no btns-disad.
	if strings.Contains(out, "btns-disad") {
		t.Errorf("page 2 pager must not disable first/last:\n%s", out)
	}
	if got := strings.Count(out, "data-um-goods-page="); got != 5+4 { // 5 nums + 4 nav
		t.Errorf("pager link count = %d, want 9:\n%s", got, out)
	}
}

func TestRenderPagingFirstPageDisabled(t *testing.T) {
	cfg := Config{
		Goods:  []Goods{{ID: 1, Name: "a", Type: "vip", Points: 1, Stock: 1}},
		Paging: Paging{PageTotal: 5, PageCurrent: 1, PagePrev: 1, PageNext: 2, PageNum: []int{1, 2, 3}},
	}
	out := renderCfg(t, cfg)
	// first + prev disabled on page 1.
	if !strings.Contains(out, `data-um-goods-page="1" class="btns-disad" data-lang="string_home">首页</a>`) {
		t.Errorf("first page link must be disabled on page 1:\n%s", out)
	}
	if !strings.Contains(out, `data-um-goods-page="1" class="btns-disad" data-lang="string_syy">上一页</a>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", out)
	}
}

func TestRenderPagingLastPageDisabled(t *testing.T) {
	cfg := Config{
		Goods:  []Goods{{ID: 1, Name: "a", Type: "vip", Points: 1, Stock: 1}},
		Paging: Paging{PageTotal: 5, PageCurrent: 5, PagePrev: 4, PageNext: 5, PageNum: []int{3, 4, 5}},
	}
	out := renderCfg(t, cfg)
	if !strings.Contains(out, `data-um-goods-page="5" class="btns-disad" data-lang="string_xyy">下一页</a>`) {
		t.Errorf("next link must be disabled on last page:\n%s", out)
	}
	if !strings.Contains(out, `data-um-goods-page="5" class="btns-disad" data-lang="string_last_page">尾页</a>`) {
		t.Errorf("last link must be disabled on last page:\n%s", out)
	}
}

func TestRenderPagingHiddenWhenSinglePage(t *testing.T) {
	out := renderCfg(t, Config{
		Goods:  []Goods{{ID: 1, Name: "a", Type: "vip", Points: 1, Stock: 1}},
		Paging: Paging{PageTotal: 1, PageCurrent: 1, PageNum: []int{1}},
	})
	if strings.Contains(out, `class="page text-center cleafix"`) {
		t.Errorf("single-page paging must not render:\n%s", out)
	}
	if !strings.Contains(out, `<div class="member-page" data-um-goods-pager>`) {
		t.Errorf("the pager wrap must still render (JS fills it):\n%s", out)
	}
}

// render: modals (static markup) ----------------------------------------------

func TestRenderModals(t *testing.T) {
	out := renderCfg(t, Config{})
	for _, want := range []string{
		`data-um-modal="confirm"`,
		`data-lang="mall_confirm_title">确认兑换</h3>`,
		`data-um-confirm-submit data-lang="mall_confirm_submit">确认兑换</button>`,
		`data-um-modal="success"`,
		`data-lang="mall_exchange_ok">兑换成功</h3>`,
		`data-um-modal="orders"`,
		`data-um-orders-list`,
		`data-um-modal="card-redeem"`,
		`data-um-card-redeem-form`,
		`name="card_no" data-um-card-no`,
		`name="card_pwd" data-um-card-pwd`,
		`data-lang="mall_redeem_card_submit">确认兑换</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("modal output missing %q:\n%s", want, out)
		}
	}
}

// render: escaping (negative cases) -------------------------------------------

func TestRenderEscapesHostileGoods(t *testing.T) {
	hostileName := `<script>alert("x")</script>`
	hostileType := `<img src=x onerror=alert(3)>`
	cfg := Config{
		Goods: []Goods{
			{ID: 1, Name: hostileName, Type: hostileType, Points: 1, Stock: 1},
		},
	}
	out := renderCfg(t, cfg)
	for _, hostile := range []string{hostileName, hostileType} {
		if strings.Contains(out, hostile) {
			t.Errorf("hostile payload not escaped: %q:\n%s", hostile, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("hostile name must be HTML-escaped:\n%s", out)
	}
}

func TestRenderEscapesHostileNameInAttrs(t *testing.T) {
	name := `x" onmouseover="alert(1)`
	cfg := Config{
		Goods: []Goods{{ID: 1, Name: name, Type: "vip", Points: 1, Stock: 2}},
	}
	out := renderCfg(t, cfg)
	if strings.Contains(out, name) {
		t.Errorf("hostile name must not break out of attributes: %q:\n%s", name, out)
	}
	if !strings.Contains(out, "&#34;") && !strings.Contains(out, "&quot;") {
		t.Errorf("hostile name quotes must be escaped:\n%s", out)
	}
}

func TestRenderSanitizesUnsafeURL(t *testing.T) {
	cfg := Config{
		URLs: URLs{
			Checkin: "javascript:alert(1)",
			Upgrade: "javascript:alert(2)",
		},
	}
	out := renderCfg(t, cfg)
	// html/template URL sanitization must not emit the raw javascript: scheme.
	if strings.Contains(out, "javascript:alert") {
		t.Errorf("unsafe URL scheme must be sanitized:\n%s", out)
	}
}
