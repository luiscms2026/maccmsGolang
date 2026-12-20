package favslisttemplate

import (
	"bytes"
	"encoding/json"
	"html"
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

// extractLangVars decodes the data-lang-vars JSON payload (HTML-unescaping the
// attribute value first), so the assertion is robust to html/template's
// attribute escaping.
func extractLangVars(t *testing.T, out string) map[string]string {
	t.Helper()
	const key = "data-lang-vars="
	idx := strings.Index(out, key)
	if idx < 0 {
		t.Fatalf("data-lang-vars not found:\n%s", out)
	}
	rest := out[idx+len(key):]
	if len(rest) == 0 || (rest[0] != '\'' && rest[0] != '"') {
		t.Fatalf("data-lang-vars not quoted: %q", rest[:min(len(rest), 40)])
	}
	quote := rest[0]
	end := strings.IndexByte(rest[1:], quote)
	if end < 0 {
		t.Fatalf("data-lang-vars unterminated:\n%s", rest[:min(len(rest), 80)])
	}
	raw := rest[1 : 1+end]
	decoded := html.UnescapeString(raw)
	var m map[string]string
	if err := json.Unmarshal([]byte(decoded), &m); err != nil {
		t.Fatalf("data-lang-vars JSON invalid %q: %v", decoded, err)
	}
	return m
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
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
	if m.ID != "favs_list" {
		t.Fatalf("ID = %q, want favs_list", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_favs_list" {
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

// row derivations (unit) ------------------------------------------------------

func TestTypeTagFallback(t *testing.T) {
	cases := []struct {
		mid      int
		typeName string
		text     string
		lang     string
	}{
		{1, "", "视频", "string_vod"},
		{2, "", "小说", "string_art"},
		{3, "", "专题", "string_topic"},
		{8, "", "演员", "site_map_actor"},
		{12, "", "漫画", "string_manga"},
		{1, "电影", "电影", ""},
		{7, "", "", ""},
	}
	for _, c := range cases {
		text, lang := typeTagOf(c.mid, c.typeName, nil)
		if text != c.text || lang != c.lang {
			t.Errorf("typeTagOf(%d, %q) = (%q, %q), want (%q, %q)",
				c.mid, c.typeName, text, lang, c.text, c.lang)
		}
	}
}

func TestGoText(t *testing.T) {
	cases := []struct {
		mid  int
		text string
		lang string
	}{
		{1, "立即观看", "novel_banner_cta_watch"},
		{2, "继续阅读", "string_continue_read"},
		{3, "查看专题", "favs_go_view_topic"},
		{8, "查看详情", "vod_view_detail"},
		{12, "继续阅读", "string_continue_read"},
		{0, "查看内容", "favs_go_view_content"},
		{99, "查看内容", "favs_go_view_content"},
	}
	for _, c := range cases {
		text, lang := goTextOf(c.mid)
		if text != c.text || lang != c.lang {
			t.Errorf("goTextOf(%d) = (%q, %q), want (%q, %q)", c.mid, text, lang, c.text, c.lang)
		}
	}
}

func TestFavKind(t *testing.T) {
	cases := []struct {
		mid  int
		kind string
	}{
		{1, "vod"}, {2, "novel"}, {12, "manga"}, {3, "default"}, {8, "default"}, {0, "default"},
	}
	for _, c := range cases {
		if got := favKindOf(c.mid); got != c.kind {
			t.Errorf("favKindOf(%d) = %q, want %q", c.mid, got, c.kind)
		}
	}
}

func TestPageURL(t *testing.T) {
	cases := []struct {
		url  string
		num  int
		want string
	}{
		{"/user/favs-PAGELINK.html", 1, "/user/favs.html"},
		{"/user/favs-PAGELINK.html", 2, "/user/favs-2.html"},
		{"/user/favs-PAGELINK.html", 10, "/user/favs-10.html"},
		{"/user/favs?page=PAGELINK", 1, "/user/favs?page=1"},
		{"/user/favs?page=PAGELINK", 5, "/user/favs?page=5"},
		{"/user/favs", 1, "/user/favs"},
	}
	for _, c := range cases {
		if got := pageURL(c.url, c.num); got != c.want {
			t.Errorf("pageURL(%q, %d) = %q, want %q", c.url, c.num, got, c.want)
		}
	}
}

// render: empty state ---------------------------------------------------------

func TestRenderEmpty(t *testing.T) {
	out := renderCfg(t, Config{Path: "/"})
	for _, want := range []string{
		`<section class="favs-list favs-list--empty" data-component="favs_list">`,
		`class="member-empty member-empty--favs" role="status"`,
		`data-lang="string_favs_empty_title">暂无收藏</p>`,
		`data-lang="string_favs_empty_hint">去首页发现喜欢的内容吧</p>`,
		`href="/" data-lang="string_goto_home">去首页看看</a>`,
		`class="pb-empty-state__svg status-page__art-svg"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "member-fav ") {
		t.Errorf("empty list must not render rows:\n%s", out)
	}
	if strings.Contains(out, "data-member-history-clear") {
		t.Errorf("empty list must not render the clear button:\n%s", out)
	}
	if strings.Contains(out, "member-pg") {
		t.Errorf("empty list must not render paging:\n%s", out)
	}
}

// render: rows -----------------------------------------------------------------

func TestRenderVodRow(t *testing.T) {
	rows := []Row{{
		UlogID:   100,
		UlogMid:  1,
		UlogTime: 1700000000,
		Data: Item{
			Link:     "/vod/1.html",
			Name:     "测试视频",
			Pic:      "/pic/1.jpg",
			TypeID:   5,
			TypeName: "电影",
		},
	}}
	out := render(t, rows)
	for _, want := range []string{
		`<section class="favs-list" data-component="favs_list">`,
		`data-lang="user_my_collection">我的收藏</h2>`,
		`class="member-fav member-fav--vod"`,
		`data-cover-auto="shape"`,
		`data-ulog-id="100" data-ulog-mid="1"`,
		`href="/vod/1.html" title="测试视频"`,
		`data-original="/pic/1.jpg"`,
		`class="member-fav__tag">电影</span>`,
		`data-lang="novel_banner_cta_watch">立即观看</span>`,
		`aria-label="取消收藏 测试视频"`,
		`data-aria-label="pb_unfav_named"`,
		`data-lang="string_qxsc">取消收藏</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("vod row output missing %q:\n%s", want, out)
		}
	}
	// vod row: play badge + shade.
	if !strings.Contains(out, `class="member-fav__shade"`) || !strings.Contains(out, `ts-icon--icon-play-line`) {
		t.Errorf("vod row must render shade + play badge:\n%s", out)
	}
	// mid 1 fav_at date (UTC default; html/template escapes the offset "+"
	// to "&#43;" in attribute context).
	if !strings.Contains(out, `datetime="2023-11-14T22:13:20&#43;00:00"`) {
		t.Errorf("datetime attr missing:\n%s", out)
	}
	if !strings.Contains(out, `>2023-11-14 22:13:20</time>`) {
		t.Errorf("mac_day text missing:\n%s", out)
	}
	// data-lang-vars decodes to {"name": "测试视频"}.
	m := extractLangVars(t, out)
	if m["name"] != "测试视频" {
		t.Fatalf("data-lang-vars name = %q, want 测试视频 (payload %v)", m["name"], m)
	}
}

func TestRenderModuleRows(t *testing.T) {
	cases := []struct {
		name    string
		row     Row
		kind    string
		tag     string
		tagLang string
		goText  string
		goLang  string
	}{
		{"novel", Row{UlogID: 1, UlogMid: 2, UlogTime: 1700000000, Data: Item{Name: "小说A", Link: "/art/1.html", Pic: "/p.jpg"}}, "novel", "小说", "string_art", "继续阅读", "string_continue_read"},
		{"topic", Row{UlogID: 2, UlogMid: 3, UlogTime: 1700000000, Data: Item{Name: "专题A", Link: "/topic/1.html"}}, "default", "专题", "string_topic", "查看专题", "favs_go_view_topic"},
		{"actor", Row{UlogID: 3, UlogMid: 8, UlogTime: 1700000000, Data: Item{Name: "演员A", Link: "/actor/1.html"}}, "default", "演员", "site_map_actor", "查看详情", "vod_view_detail"},
		{"manga", Row{UlogID: 4, UlogMid: 12, UlogTime: 1700000000, Data: Item{Name: "漫画A", Link: "/manga/1.html", Pic: "/m.jpg"}}, "manga", "漫画", "string_manga", "继续阅读", "string_continue_read"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := render(t, []Row{c.row})
			if !strings.Contains(out, "member-fav member-fav--"+c.kind) {
				t.Errorf("kind class missing:\n%s", out)
			}
			if !strings.Contains(out, `data-lang="`+c.tagLang+`">`+c.tag+`</span>`) {
				t.Errorf("type tag missing (lang %q text %q):\n%s", c.tagLang, c.tag, out)
			}
			if !strings.Contains(out, `data-lang="`+c.goLang+`">`+c.goText+`</span>`) {
				t.Errorf("go text missing:\n%s", out)
			}
			// Only mid 1 renders the play badge / data-cover-auto shape.
			if strings.Contains(out, `data-cover-auto="shape"`) || strings.Contains(out, "member-fav__play") {
				t.Errorf("non-vod row must not render the play badge:\n%s", out)
			}
			// mid 2 renders the book cover kind (and, with a pic, the book shell).
			if c.name == "novel" {
				if !strings.Contains(out, `data-cover-kind="book"`) {
					t.Errorf("novel row must render data-cover-kind=book:\n%s", out)
				}
				if !strings.Contains(out, "member-fav__book-cover") || !strings.Contains(out, "nv-book__ph") {
					t.Errorf("novel row with pic must render the book shell:\n%s", out)
				}
			}
		})
	}
}

func TestRenderRemovedContent(t *testing.T) {
	rows := []Row{{
		UlogID:   200,
		UlogMid:  1,
		UlogTime: 1700000000,
		Data:     Item{},
	}}
	out := render(t, rows)
	for _, want := range []string{
		`href="javascript:;"`,
		`title="内容已下架"`,
		`data-lang-title="content_removed"`,
		`data-lang="content_removed">内容已下架</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("removed-content output missing %q:\n%s", want, out)
		}
	}
	// A removed fav still has its module-default type tag (mid 1 → 视频).
	if !strings.Contains(out, `data-lang="string_vod">视频</span>`) {
		t.Errorf("removed vod must still render the module type tag:\n%s", out)
	}
	m := extractLangVars(t, out)
	if m["name"] != "内容已下架" {
		t.Fatalf("data-lang-vars name = %q, want 内容已下架", m["name"])
	}
}

// render: cover ---------------------------------------------------------------

func TestRenderCoverPortrait(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 1, UlogTime: 1700000000,
		Data: Item{Name: "视频A", Link: "/vod/1.html", Pic: "/p.jpg", TypeID: 5},
	}}
	r := &Resolvers{
		TypeCover: func(typeID int) *TypeCover {
			return &TypeCover{Ratio: "3-4", W: 3, H: 4, Orient: OrientVertical}
		},
	}
	out := renderCfg(t, Config{Rows: rows, Resolvers: r})
	if !strings.Contains(out, "member-fav--portrait") {
		t.Errorf("vertical cover must add portrait modifier:\n%s", out)
	}
	if !strings.Contains(out, `style="aspect-ratio: 3 / 4"`) {
		t.Errorf("aspect-ratio style missing:\n%s", out)
	}
	// mid 1 keeps data-cover-auto="shape" even with a cover.
	if !strings.Contains(out, `data-cover-auto="shape"`) {
		t.Errorf("mid 1 must keep data-cover-auto=shape:\n%s", out)
	}
}

func TestRenderCoverFitOnNonVod(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 12, UlogTime: 1700000000,
		Data: Item{Name: "漫画A", Link: "/manga/1.html", Pic: "/m.jpg", TypeID: 9},
	}}
	r := &Resolvers{
		TypeCover: func(typeID int) *TypeCover {
			return &TypeCover{Ratio: "16-9", W: 16, H: 9, Orient: OrientHorizontal}
		},
	}
	out := renderCfg(t, Config{Rows: rows, Resolvers: r})
	if !strings.Contains(out, `data-cover-auto="fit"`) {
		t.Errorf("non-vod row with cover must set data-cover-auto=fit:\n%s", out)
	}
	if strings.Contains(out, "member-fav--portrait") {
		t.Errorf("horizontal cover must not add portrait modifier:\n%s", out)
	}
	if !strings.Contains(out, `style="aspect-ratio: 16 / 9"`) {
		t.Errorf("aspect-ratio style missing:\n%s", out)
	}
}

func TestRenderNoCover(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 1, UlogTime: 1700000000,
		Data: Item{Name: "视频A", Link: "/vod/1.html"},
	}}
	out := renderCfg(t, Config{Rows: rows, Resolvers: nil})
	if strings.Contains(out, "aspect-ratio") {
		t.Errorf("no cover must not emit aspect-ratio:\n%s", out)
	}
	if strings.Contains(out, "member-fav--portrait") {
		t.Errorf("no cover must not emit portrait:\n%s", out)
	}
}

// render: paging --------------------------------------------------------------

func TestRenderPaging(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 1, UlogTime: 1700000000,
		Data: Item{Name: "视频A", Link: "/vod/1.html"},
	}}
	cfg := Config{
		Rows: rows,
		Paging: Paging{
			RecordTotal: 100, PageTotal: 10, PageCurrent: 2,
			PageURL: "/user/favs-PAGELINK.html", PageSp: "-",
			PagePrev: 1, PageNext: 3, PageNum: []int{1, 2, 3, 4, 5},
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="pg member-pg member-pg--favs"`,
		`data-page-total="10" data-page-current="2"`,
		`data-page-url="/user/favs-PAGELINK.html" data-page-sp="-"`,
		`href="/user/favs.html" data-lang="string_home">首页</a>`,
		`href="/user/favs.html" data-lang="string_syy">上一页</a>`,
		`href="/user/favs-3.html" data-lang="string_xyy">下一页</a>`,
		`href="/user/favs-10.html" data-lang="string_last_page">尾页</a>`,
		`class="member-pg__num on" href="/user/favs-2.html">2</a>`,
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
	rows := []Row{{UlogID: 1, UlogMid: 1, UlogTime: 1, Data: Item{Name: "a"}}}
	out := renderCfg(t, Config{
		Rows:   rows,
		Paging: Paging{RecordTotal: 5, PageTotal: 1, PageCurrent: 1, PageNum: []int{1}},
	})
	if strings.Contains(out, "member-pg") {
		t.Errorf("single-page paging must not render:\n%s", out)
	}
}

func TestRenderCountBadges(t *testing.T) {
	rows := []Row{{UlogID: 1, UlogMid: 1, UlogTime: 1, Data: Item{Name: "a"}}}
	out := renderCfg(t, Config{Rows: rows, Paging: Paging{RecordTotal: 42}})
	if !strings.Contains(out, `class="member-favs__count"><span data-lang="string_vod_zg">共</span> <strong>42</strong> <span data-lang="string_gbook_t">条</span></p>`) {
		t.Errorf("desktop count badge missing:\n%s", out)
	}
	if !strings.Contains(out, `class="member-favs__count member-favs__count--mobile"`) {
		t.Errorf("mobile count badge missing:\n%s", out)
	}
	if !strings.Contains(out, `<strong>42</strong> <span data-lang="favs_count_suffix_mobile">条收藏</span>`) {
		t.Errorf("mobile count badge text missing:\n%s", out)
	}
	// zero record_total → no badges.
	out = renderCfg(t, Config{Rows: rows, Paging: Paging{RecordTotal: 0}})
	if strings.Contains(out, "member-favs__count") {
		t.Errorf("zero record_total must not render count badges:\n%s", out)
	}
}

// render: escaping (negative cases) -------------------------------------------

func TestRenderEscapesHostileData(t *testing.T) {
	hostileName := `<script>alert("x")</script>`
	hostileLink := `javascript:alert(1)`
	hostilePic := `x" onerror="alert(2)`
	hostileType := `<img src=x onerror=alert(3)>`
	rows := []Row{{
		UlogID:   1,
		UlogMid:  1,
		UlogTime: 1700000000,
		Data: Item{
			Link:     hostileLink,
			Name:     hostileName,
			Pic:      hostilePic,
			TypeName: hostileType,
		},
	}}
	out := render(t, rows)
	// None of the hostile payloads may survive verbatim: markup in text,
	// a javascript: URL scheme, or a quoted attribute break-out.
	for _, hostile := range []string{hostileName, hostileLink, hostilePic, hostileType} {
		if strings.Contains(out, hostile) {
			t.Errorf("hostile payload not escaped/sanitized: %q:\n%s", hostile, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("hostile name must be HTML-escaped:\n%s", out)
	}
	// data-lang-vars must still be a valid JSON payload.
	m := extractLangVars(t, out)
	if m["name"] != hostileName {
		t.Fatalf("data-lang-vars name = %q, want the original hostile name", m["name"])
	}
}

func TestRenderNameWithQuotes(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 1, UlogTime: 1700000000,
		Data: Item{Name: `He's "quoted" & <tag>`, Link: "/vod/1.html"},
	}}
	out := render(t, rows)
	if strings.Contains(out, `<tag>`) {
		t.Errorf("name must not inject markup:\n%s", out)
	}
	m := extractLangVars(t, out)
	if m["name"] != `He's "quoted" & <tag>` {
		t.Fatalf("data-lang-vars name = %q, want the original name", m["name"])
	}
}
