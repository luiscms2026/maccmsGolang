package userplogpanel

import (
	"bytes"
	"strconv"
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

func render(t *testing.T, rows []Row) string {
	t.Helper()
	return renderCfg(t, Config{Rows: rows})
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
	if m.ID != "user_plog_panel" {
		t.Fatalf("ID = %q, want user_plog_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_plog_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.StyleMode != "peer_only" {
		t.Fatalf("style_mode = %q, want peer_only", m.StyleMode)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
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

// type labels -----------------------------------------------------------------

func TestTypeLabels(t *testing.T) {
	cases := map[int]string{
		1:  "金币充值",
		2:  "注册推广",
		3:  "访问推广",
		4:  "一级分销",
		5:  "二级分销",
		6:  "三级分销",
		7:  "金币开通会员",
		8:  "金币购买内容",
		9:  "金币提现",
		10: "签到里程碑奖励",
		11: "任务/签到奖励",
		12: "商城兑换",
		13: "秒杀",
		14: "注册赠送积分",
		15: "邀请里程碑奖励",
		16: "秒杀到账",
	}
	if len(typeLabels) != 16 {
		t.Fatalf("typeLabels has %d entries, want 16", len(typeLabels))
	}
	for code, text := range cases {
		l, ok := typeLabels[code]
		if !ok {
			t.Errorf("typeLabels missing code %d", code)
			continue
		}
		if l.Text != text {
			t.Errorf("typeLabels[%d].Text = %q, want %q", code, l.Text, text)
		}
		if l.Lang != "user_plog_type_"+strconv.Itoa(code) {
			t.Errorf("typeLabels[%d].Lang = %q", code, l.Lang)
		}
	}
}

// income derivation (unit) ----------------------------------------------------

func TestIsIncome(t *testing.T) {
	// Positive → income, negative → expense regardless of type.
	if !isIncome(8, 100) {
		t.Errorf("isIncome(8, 100) = false, want true")
	}
	if isIncome(1, -100) {
		t.Errorf("isIncome(1, -100) = true, want false")
	}
	// Zero points: the type code breaks the tie.
	for _, incomeType := range []int{1, 2, 3, 4, 5, 6, 10, 11, 14, 15, 16} {
		if !isIncome(incomeType, 0) {
			t.Errorf("isIncome(%d, 0) = false, want true (income type)", incomeType)
		}
	}
	for _, expenseType := range []int{7, 8, 9, 12, 13} {
		if isIncome(expenseType, 0) {
			t.Errorf("isIncome(%d, 0) = true, want false (expense type)", expenseType)
		}
	}
	// Unknown type with zero points → expense (not in _income_types).
	if isIncome(99, 0) {
		t.Errorf("isIncome(99, 0) = true, want false")
	}
}

// render: empty state ---------------------------------------------------------

func TestRenderEmpty(t *testing.T) {
	out := renderCfg(t, DefaultConfig())
	for _, want := range []string{
		`<div class="pb-plog" data-component="user_plog_panel">`,
		`<li class="member-empty pb-empty-state" style="list-style:none">`,
		`data-lang="user_plog_empty">暂无金币记录</p>`,
		`data-lang="user_plog_empty_hint">签到、充值或兑换后会显示在这里</p>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `class="member-row pb-plog__row"`) {
		t.Errorf("empty list must not render rows:\n%s", out)
	}
	if strings.Contains(out, "member-pg") {
		t.Errorf("empty list must not render paging:\n%s", out)
	}
}

// render: tabs -----------------------------------------------------------------

func TestRenderTabsDefault(t *testing.T) {
	out := renderCfg(t, Config{})
	if !strings.Contains(out, `<nav class="member-tabs member-tabs--plog" data-lang-aria-label="str_shaixuan" aria-label="筛选">`) {
		t.Errorf("tabs nav missing:\n%s", out)
	}
	if !strings.Contains(out, `href="/user/plog" class="member-tabs__link is-on" aria-current="page" data-lang="string_all">全部</a>`) {
		t.Errorf("all tab (active) missing:\n%s", out)
	}
	if !strings.Contains(out, `href="/user/plog?filter=income" class="member-tabs__link" data-lang="user_plog_income">收入</a>`) {
		t.Errorf("income tab missing:\n%s", out)
	}
	if !strings.Contains(out, `href="/user/plog?filter=expense" class="member-tabs__link" data-lang="user_plog_expense">支出</a>`) {
		t.Errorf("expense tab missing:\n%s", out)
	}
}

func TestRenderTabsFiltered(t *testing.T) {
	cases := []struct {
		filter string
		onText string
		onLang string
		onHref string
	}{
		{"income", "收入", "user_plog_income", "/user/plog?filter=income"},
		{"expense", "支出", "user_plog_expense", "/user/plog?filter=expense"},
		// trimmed filter: " income " behaves as "income".
		{" income ", "收入", "user_plog_income", "/user/plog?filter=income"},
	}
	for _, c := range cases {
		t.Run(c.filter, func(t *testing.T) {
			out := renderCfg(t, Config{Filter: c.filter})
			want := `href="` + c.onHref + `" class="member-tabs__link is-on" aria-current="page" data-lang="` + c.onLang + `">` + c.onText + `</a>`
			if !strings.Contains(out, want) {
				t.Errorf("filtered tab %q not active:\n%s", c.filter, out)
			}
			// The other tabs must not carry aria-current.
			if c.onText != "全部" && strings.Contains(out, `data-lang="string_all">全部</a>`) {
				// all tab present but not active
				if strings.Contains(out, `class="member-tabs__link is-on" aria-current="page" data-lang="string_all"`) {
					t.Errorf("all tab must not be active for filter %q:\n%s", c.filter, out)
				}
			}
		})
	}
}

// render: rows -----------------------------------------------------------------

func TestRenderIncomeRow(t *testing.T) {
	rows := []Row{{
		PlogType:    1,
		PlogPoints:  100,
		PlogRemarks: "",
		PlogTime:    1700000000,
	}}
	out := render(t, rows)
	for _, want := range []string{
		`<li class="member-row pb-plog__row">`,
		`data-lang="user_plog_type_1">金币充值</h3>`,
		`class="pb-plog__points pb-plog__points--income">&#43;100 <span class="pb-plog__unit" data-lang="user_plog_points_unit">积分</span></span>`,
		`class="pb-plog__sep" aria-hidden="true">·</span>`,
		`datetime="2023-11-14T22:13:20&#43;00:00"`,
		`>2023-11-14 22:13:20</time>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("income row output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderExpenseRow(t *testing.T) {
	rows := []Row{{
		PlogType:   8,
		PlogPoints: -50,
		PlogTime:   1700000000,
	}}
	out := render(t, rows)
	if !strings.Contains(out, `data-lang="user_plog_type_8">金币购买内容</h3>`) {
		t.Errorf("expense row title missing:\n%s", out)
	}
	if !strings.Contains(out, `class="pb-plog__points pb-plog__points--expense">-50 <span class="pb-plog__unit"`) {
		t.Errorf("expense row points missing:\n%s", out)
	}
	if strings.Contains(out, "pb-plog__points--income") {
		t.Errorf("expense row must not carry income modifier:\n%s", out)
	}
}

func TestRenderZeroPointTieBreaker(t *testing.T) {
	// Zero points + income type (10) → income, no sign.
	income := render(t, []Row{{PlogType: 10, PlogPoints: 0, PlogTime: 1}})
	if !strings.Contains(income, `pb-plog__points--income">0 <span class="pb-plog__unit"`) {
		t.Errorf("zero-point income type must be income with no sign:\n%s", income)
	}
	// Zero points + expense type (12) → expense, no sign.
	expense := render(t, []Row{{PlogType: 12, PlogPoints: 0, PlogTime: 1}})
	if !strings.Contains(expense, `pb-plog__points--expense">0 <span class="pb-plog__unit"`) {
		t.Errorf("zero-point expense type must be expense with no sign:\n%s", expense)
	}
	// Neither output may render a sign prefix before the zero.
	if strings.Contains(income, `>+0 <`) || strings.Contains(income, `>-0 <`) {
		t.Errorf("zero points must not render a sign:\n%s", income)
	}
}

func TestRenderRemarksOverride(t *testing.T) {
	rows := []Row{{
		PlogType:    1,
		PlogPoints:  10,
		PlogRemarks: "自定义备注 <b>bold</b>",
		PlogTime:    1700000000,
	}}
	out := render(t, rows)
	// remarks are the title; no data-lang attribute on the h3.
	if !strings.Contains(out, `<h3 class="member-row__title">自定义备注 &lt;b&gt;bold&lt;/b&gt;</h3>`) {
		t.Errorf("remarks title (escaped) missing:\n%s", out)
	}
	if strings.Contains(out, `data-lang="user_plog_type_1"`) {
		t.Errorf("remarks row must not render the type label:\n%s", out)
	}
}

func TestRenderUnknownType(t *testing.T) {
	rows := []Row{{PlogType: 99, PlogPoints: 5, PlogTime: 1}}
	out := render(t, rows)
	if !strings.Contains(out, `<h3 class="member-row__title"></h3>`) {
		t.Errorf("unknown type must render an empty title h3:\n%s", out)
	}
	// type 99 with positive points is still income (sign wins).
	if !strings.Contains(out, `pb-plog__points--income">&#43;5 <span`) {
		t.Errorf("unknown type positive points must be income:\n%s", out)
	}
}

// render: paging --------------------------------------------------------------

func TestRenderPaging(t *testing.T) {
	rows := []Row{{PlogType: 1, PlogPoints: 100, PlogTime: 1700000000}}
	cfg := Config{
		Rows: rows,
		Paging: Paging{
			RecordTotal: 100, PageTotal: 10, PageCurrent: 2,
			PageURL: "/user/plog-PAGELINK.html", PageSp: "-",
			PagePrev: 1, PageNext: 3, PageNum: []int{1, 2, 3, 4, 5},
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="pg member-pg member-pg--plog"`,
		`data-page-total="10" data-page-current="2"`,
		`data-page-url="/user/plog-PAGELINK.html" data-page-sp="-"`,
		`href="/user/plog.html" data-lang="string_home">首页</a>`,
		`href="/user/plog.html" data-lang="string_syy">上一页</a>`,
		`href="/user/plog-3.html" data-lang="string_xyy">下一页</a>`,
		`href="/user/plog-10.html" data-lang="string_last_page">尾页</a>`,
		`class="member-pg__num on" href="/user/plog-2.html">2</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("paging output missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, `class="member-pg__num`); got != 5 {
		t.Errorf("page num count = %d, want 5:\n%s", got, out)
	}
}

func TestRenderPagingHiddenWhenSinglePage(t *testing.T) {
	rows := []Row{{PlogType: 1, PlogPoints: 1, PlogTime: 1}}
	out := renderCfg(t, Config{
		Rows:   rows,
		Paging: Paging{RecordTotal: 5, PageTotal: 1, PageCurrent: 1, PageNum: []int{1}},
	})
	if strings.Contains(out, "member-pg") {
		t.Errorf("single-page paging must not render:\n%s", out)
	}
}

func TestRenderPagingHiddenWhenNoRows(t *testing.T) {
	out := renderCfg(t, Config{
		Paging: Paging{RecordTotal: 100, PageTotal: 10, PageCurrent: 2, PageNum: []int{1, 2}},
	})
	if strings.Contains(out, "member-pg") {
		t.Errorf("paging must not render when there are no rows (even with record_total > 1):\n%s", out)
	}
}

// render: URL resolver ---------------------------------------------------------

func TestRenderCustomURLResolver(t *testing.T) {
	r := &Resolvers{
		URL: func(filter string) string {
			return "/sub/member/plog?f=" + filter
		},
	}
	out := renderCfg(t, Config{Resolvers: r})
	if !strings.Contains(out, `href="/sub/member/plog?f=" class="member-tabs__link is-on"`) {
		t.Errorf("custom resolver all URL missing:\n%s", out)
	}
	if !strings.Contains(out, `href="/sub/member/plog?f=income" class="member-tabs__link"`) {
		t.Errorf("custom resolver income URL missing:\n%s", out)
	}
}

// render: escaping (negative cases) -------------------------------------------

func TestRenderEscapesHostileData(t *testing.T) {
	hostileRemark := `<script>alert("x")</script>`
	rows := []Row{{
		PlogType:    1,
		PlogPoints:  100,
		PlogRemarks: hostileRemark,
		PlogTime:    1700000000,
	}}
	out := render(t, rows)
	if strings.Contains(out, hostileRemark) {
		t.Errorf("hostile remark not escaped/sanitized: %q:\n%s", hostileRemark, out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("hostile remark must be HTML-escaped:\n%s", out)
	}
}

func TestRenderRemarksWithQuotes(t *testing.T) {
	rows := []Row{{
		PlogType:    1,
		PlogPoints:  10,
		PlogRemarks: `He's "quoted" & <tag>`,
		PlogTime:    1700000000,
	}}
	out := render(t, rows)
	if strings.Contains(out, `<tag>`) {
		t.Errorf("remark must not inject markup:\n%s", out)
	}
	if !strings.Contains(out, `He&#39;s &#34;quoted&#34; &amp; &lt;tag&gt;`) {
		t.Errorf("remark quote escaping wrong:\n%s", out)
	}
}

// render: time resolver --------------------------------------------------------

func TestRenderZeroTime(t *testing.T) {
	rows := []Row{{PlogType: 1, PlogPoints: 10, PlogTime: 0}}
	out := render(t, rows)
	if !strings.Contains(out, `datetime="1970-01-01T00:00:00&#43;00:00"`) {
		t.Errorf("zero time must render the epoch datetime:\n%s", out)
	}
	if !strings.Contains(out, `<time datetime="1970-01-01T00:00:00&#43;00:00"></time>`) {
		t.Errorf("zero time must render an empty visible text:\n%s", out)
	}
}
