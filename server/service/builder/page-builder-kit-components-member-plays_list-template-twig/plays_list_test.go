package playslisttemplate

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

func intPtr(v int) *int { return &v }

// extractLangVars decodes the first data-lang-vars JSON payload (HTML-unescaping
// the attribute value first), so the assertion is robust to html/template's
// attribute escaping.
func extractLangVars(t *testing.T, out string) map[string]any {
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
	var m map[string]any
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

func TestSchemaShowClear(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("Schema() = %v, want exactly the show_clear entry", s)
	}
	sc, ok := s["show_clear"]
	if !ok {
		t.Fatalf("Schema() missing show_clear: %v", s)
	}
	if sc.Type != "boolean" || sc.Trait != "show_clear" {
		t.Fatalf("show_clear schema = %+v, want boolean/show_clear", sc)
	}
	if b, ok := sc.Default.(bool); !ok || !b {
		t.Fatalf("show_clear default = %v (%T), want true", sc.Default, sc.Default)
	}

	p := DefaultProps()
	if p.ShowClear == nil || !*p.ShowClear {
		t.Fatalf("DefaultProps().ShowClear = %v, want true", p.ShowClear)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	// Normalize: nil → true, explicit false preserved.
	f := false
	if got := (Props{}).Normalize(); got.ShowClear == nil || !*got.ShowClear {
		t.Fatalf("Normalize() of unset = %+v, want true", got)
	}
	if got := (Props{ShowClear: &f}).Normalize(); got.ShowClear == nil || *got.ShowClear {
		t.Fatalf("Normalize() of false = %+v, want false preserved", got)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "plays_list" {
		t.Fatalf("ID = %q, want plays_list", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_plays_list" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Context.Requires)
	}
	if len(m.Props) != 1 {
		t.Fatalf("meta props = %d, want 1", len(m.Props))
	}
}

// row derivations (unit) ------------------------------------------------------

func TestComputePct(t *testing.T) {
	cases := []struct {
		name string
		row  Row
		want int
	}{
		{"watch_progress wins", Row{UlogWatchProgress: 42, UlogPoint: 1, UlogDuration: 100}, 42},
		{"point/duration", Row{UlogPoint: 3725, UlogDuration: 7450}, 50},
		{"round down", Row{UlogPoint: 100, UlogDuration: 300}, 33},
		{"sub-1 floors to 1", Row{UlogPoint: 1, UlogDuration: 6000}, 1},
		{"zero", Row{}, 0},
		{"clamp over 100", Row{UlogWatchProgress: 150}, 100},
		{"point without duration", Row{UlogPoint: 60}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := computePct(c.row); got != c.want {
				t.Errorf("computePct(%+v) = %d, want %d", c.row, got, c.want)
			}
		})
	}
}

func TestWatchedAtFormat(t *testing.T) {
	cases := []struct {
		point int
		want  string
	}{
		{3725, "1:02:05"},
		{125, "2:05"},
		{5, "0:05"},
		{3600, "1:00:00"},
		{7325, "2:02:05"},
	}
	for _, c := range cases {
		if got := watchedAtFormat(c.point); got != c.want {
			t.Errorf("watchedAtFormat(%d) = %q, want %q", c.point, got, c.want)
		}
	}
}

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
		{12, "", "漫画", "string_manga"},
		{1, "电影", "电影", ""},
		// mid 8 (actor) is NOT mapped by plays_list (unlike favs_list).
		{8, "", "", ""},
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

func TestPlayKind(t *testing.T) {
	cases := []struct {
		mid  int
		kind string
	}{
		{1, "vod"}, {2, "novel"}, {12, "manga"}, {3, "default"}, {8, "default"}, {0, "default"},
	}
	for _, c := range cases {
		if got := playKindOf(c.mid); got != c.kind {
			t.Errorf("playKindOf(%d) = %q, want %q", c.mid, got, c.kind)
		}
	}
}

func TestEpisodeWatched(t *testing.T) {
	cases := []struct {
		name     string
		explicit *int
		watched  int
		want     int
	}{
		{"fallback to episode.watched", nil, 5, 5},
		{"explicit zero wins", intPtr(0), 5, 0},
		{"explicit wins", intPtr(3), 5, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			row := Row{EpisodeWatched: c.explicit, Episode: Episode{Watched: c.watched}}
			if got := episodeWatched(row); got != c.want {
				t.Errorf("episodeWatched() = %d, want %d", got, c.want)
			}
		})
	}
}

func TestPageURL(t *testing.T) {
	cases := []struct {
		url  string
		num  int
		want string
	}{
		{"/user/plays-PAGELINK.html", 1, "/user/plays.html"},
		{"/user/plays-PAGELINK.html", 2, "/user/plays-2.html"},
		{"/user/plays-PAGELINK.html", 10, "/user/plays-10.html"},
		{"/user/plays?page=PAGELINK", 1, "/user/plays?page=1"},
		{"/user/plays?page=PAGELINK", 5, "/user/plays?page=5"},
		{"/user/plays", 1, "/user/plays"},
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
		`<section class="plays-list" data-component="plays_list">`,
		`class="plays-list__head plays-list__head--desktop"`,
		`data-lang="string_play_history">播放记录</h2>`,
		`<li class="plays-list__empty" role="status">`,
		`data-lang="user_play_log_empty">暂无播放记录</p>`,
		`data-lang="plays_empty_hint">看过的视频、小说、漫画会出现在这里</p>`,
		`<a class="plays-list__empty-cta" href="/" data-lang="string_goto_home">去首页看看</a>`,
		`ts-icon--icon-history plays-list__empty-ico`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "plays-list__item ") {
		t.Errorf("empty list must not render rows:\n%s", out)
	}
	if strings.Contains(out, "data-member-history-clear") {
		t.Errorf("empty list must not render the clear button:\n%s", out)
	}
	if strings.Contains(out, "member-pg") {
		t.Errorf("empty list must not render paging:\n%s", out)
	}
}

// render: vod row -------------------------------------------------------------

func TestRenderVodRowProgress(t *testing.T) {
	rows := []Row{{
		UlogID:            100,
		UlogMid:           1,
		UlogTime:          1700000000,
		UlogWatchProgress: 42,
		Data:              Item{Link: "/vod/1.html", Name: "测试视频", Pic: "/pic/1.jpg", Type: ItemType{TypeID: 5, TypeName: "电影"}},
	}}
	out := render(t, rows)
	for _, want := range []string{
		`<li class="plays-list__item plays-list__item--vod member-history__item" data-cover-auto="shape" data-ulog-id="100" data-ulog-mid="1" data-search-title="测试视频">`,
		`class="plays-list__thumb member-history__thumb" href="/vod/1.html" title="测试视频"`,
		`data-original="/pic/1.jpg"`,
		`<span class="plays-list__thumb-progress member-history__thumb-progress" aria-hidden="true">42%</span>`,
		`class="plays-list__type member-history__type">电影</span>`,
		`datetime="2023-11-14T22:13:20&#43;00:00"`,
		`>2023-11-14 22:13:20</time>`,
		`role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="42" aria-label="观看进度 42%" data-aria-label="pb_watch_progress"`,
		`style="width: 42%"`,
		`data-lang="string_jxbofang">继续播放</span>`,
		`ts-icon--icon-play-line plays-list__continue-ico`,
		`data-member-history-del data-ulog-id="100"`,
		`data-ulog-type="4" aria-label="删除这条记录" data-lang-aria-label="plays_delete_record_aria"`,
		`<span data-lang="string_sc">删除</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("vod row output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "plays-list__play-badge") {
		t.Errorf("vod row with progress must not render the play badge:\n%s", out)
	}
	m := extractLangVars(t, out)
	if m["pct"] != float64(42) {
		t.Fatalf("progress data-lang-vars pct = %v, want 42 (payload %v)", m["pct"], m)
	}
}

func TestRenderVodRowPlayBadge(t *testing.T) {
	rows := []Row{{
		UlogID:  1,
		UlogMid: 1,
		Data:    Item{Name: "视频A", Link: "/vod/1.html"},
	}}
	out := render(t, rows)
	if !strings.Contains(out, `class="plays-list__play-badge" aria-hidden="true"`) {
		t.Errorf("vod row without progress must render the play badge:\n%s", out)
	}
	if !strings.Contains(out, `ts-icon--icon-play-line plays-list__play-ico`) {
		t.Errorf("play badge icon missing:\n%s", out)
	}
	if strings.Contains(out, "plays-list__thumb-progress") || strings.Contains(out, "plays-list__progress") {
		t.Errorf("zero progress must not render progress bar:\n%s", out)
	}
}

// render: module rows (novel / manga) ----------------------------------------

func TestRenderNovelRow(t *testing.T) {
	rows := []Row{{
		UlogID:    1,
		UlogMid:   2,
		UlogTime:  1700000000,
		UlogPoint: 125,
		UlogNid:   3,
		Data:      Item{Name: "小说A", Link: "/art/1.html", Pic: "/p.jpg"},
	}}
	out := render(t, rows)
	for _, want := range []string{
		`plays-list__item plays-list__item--novel`,
		`data-lang="string_art">小说</span>`,
		`<span data-lang="art_read_chapter_ordinal">第</span>3<span data-lang="art_read_chapter_unit">章</span>`,
		`<span data-lang="plays_watched_prefix">已看</span> 2:05`,
		`data-lang="string_continue_read">继续阅读</span>`,
		`ts-icon--icon-book plays-list__continue-ico`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("novel row output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "plays-list__play-badge") {
		t.Errorf("novel row must not render the play badge:\n%s", out)
	}
}

func TestRenderMangaRowOrdinal(t *testing.T) {
	rows := []Row{{
		UlogID:  2,
		UlogMid: 12,
		UlogNid: 5,
		Data:    Item{Name: "漫画A", Link: "/manga/1.html"},
	}}
	out := render(t, rows)
	if !strings.Contains(out, `plays-list__item--manga`) {
		t.Errorf("manga kind class missing:\n%s", out)
	}
	if !strings.Contains(out, `<span data-lang="art_read_chapter_ordinal">第</span>5<span data-lang="string_manga_hua">话</span>`) {
		t.Errorf("manga ordinal missing:\n%s", out)
	}
}

// render: episode badge -------------------------------------------------------

func TestRenderEpisodeBadge(t *testing.T) {
	rows := []Row{{
		UlogID:         1,
		UlogMid:        1,
		UlogTime:       1700000000,
		EpisodeWatched: intPtr(3),
		Episode:        Episode{Name: "第2集", Total: 12},
		Data:           Item{Name: "视频A", Link: "/vod/1.html"},
	}}
	out := render(t, rows)
	if !strings.Contains(out, `class="plays-list__ep plays-list__ep--badge">第2集 · <span data-lang="plays_ep_of_total"`) {
		t.Errorf("episode badge missing:\n%s", out)
	}
	if !strings.Contains(out, `>已看 3/12 集</span>`) {
		t.Errorf("episode badge watched text missing:\n%s", out)
	}
	m := extractLangVars(t, out)
	if m["done"] != float64(3) || m["total"] != float64(12) {
		t.Fatalf("episode data-lang-vars = %v, want {done:3, total:12}", m)
	}
}

func TestRenderEpisodeBadgeHiddenWhenSingle(t *testing.T) {
	rows := []Row{{
		UlogID:  1,
		UlogMid: 1,
		Episode: Episode{Name: "正片", Total: 1},
		Data:    Item{Name: "视频A", Link: "/vod/1.html"},
	}}
	out := render(t, rows)
	if strings.Contains(out, "plays-list__ep--badge") {
		t.Errorf("single episode must not render the badge:\n%s", out)
	}
}

// render: unknown content -----------------------------------------------------

func TestRenderUnknownContent(t *testing.T) {
	rows := []Row{{
		UlogID:  200,
		UlogMid: 1,
		Data:    Item{},
	}}
	out := render(t, rows)
	for _, want := range []string{
		`href="javascript:;"`,
		`title="未知内容"`,
		`data-lang-title="unknown_content"`,
		`data-lang="unknown_content">未知内容</a>`,
		`data-search-title="未知内容"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("unknown-content output missing %q:\n%s", want, out)
		}
	}
	// mid 1 still gets the module-default type tag (视频).
	if !strings.Contains(out, `data-lang="string_vod">视频</span>`) {
		t.Errorf("unknown vod must still render the module type tag:\n%s", out)
	}
}

// render: cover ---------------------------------------------------------------

func TestRenderCoverPortrait(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 1, UlogTime: 1700000000,
		Data: Item{Name: "视频A", Link: "/vod/1.html", Pic: "/p.jpg", Type: ItemType{TypeID: 5}},
	}}
	r := &Resolvers{
		TypeCover: func(typeID int) *TypeCover {
			return &TypeCover{Ratio: "3-4", W: 3, H: 4, Orient: OrientVertical}
		},
	}
	out := renderCfg(t, Config{Rows: rows, Resolvers: r})
	if !strings.Contains(out, "plays-list__item--portrait") {
		t.Errorf("vertical cover must add portrait modifier:\n%s", out)
	}
	if !strings.Contains(out, `style="aspect-ratio: 3 / 4"`) {
		t.Errorf("aspect-ratio style missing:\n%s", out)
	}
	if !strings.Contains(out, `data-cover-auto="shape"`) {
		t.Errorf("mid 1 must keep data-cover-auto=shape:\n%s", out)
	}
}

func TestRenderCoverFitOnNonVod(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 12, UlogTime: 1700000000,
		Data: Item{Name: "漫画A", Link: "/manga/1.html", Pic: "/m.jpg", Type: ItemType{TypeID: 9}},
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
	if strings.Contains(out, "plays-list__item--portrait") {
		t.Errorf("horizontal cover must not add portrait modifier:\n%s", out)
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
	if strings.Contains(out, "plays-list__item--portrait") {
		t.Errorf("no cover must not emit portrait:\n%s", out)
	}
}

// render: group ids -----------------------------------------------------------

func TestRenderGroupIDs(t *testing.T) {
	rows := []Row{{
		UlogID: 1, UlogMid: 1, UlogTime: 1,
		UlogGroupIDs: []int{10, 20, 30},
		Data:         Item{Name: "a", Link: "/vod/1.html"},
	}}
	out := render(t, rows)
	if !strings.Contains(out, `data-ulog-ids="10,20,30"`) {
		t.Errorf("multi-group row must render data-ulog-ids:\n%s", out)
	}

	rows[0].UlogGroupIDs = []int{10}
	out = render(t, rows)
	if strings.Contains(out, "data-ulog-ids=") {
		t.Errorf("single-group row must not render data-ulog-ids:\n%s", out)
	}
}

// render: show_clear ----------------------------------------------------------

func TestRenderShowClearFalse(t *testing.T) {
	rows := []Row{{UlogID: 1, UlogMid: 1, UlogTime: 1, Data: Item{Name: "a", Link: "/vod/1.html"}}}
	f := false
	out := renderCfg(t, Config{Rows: rows, Props: Props{ShowClear: &f}})
	if strings.Contains(out, "data-member-history-clear") {
		t.Errorf("show_clear=false must hide the clear button:\n%s", out)
	}
	// default (nil) still shows it.
	out = render(t, rows)
	if !strings.Contains(out, "data-member-history-clear") {
		t.Errorf("default show_clear must render the clear button:\n%s", out)
	}
}

// render: paging --------------------------------------------------------------

func TestRenderPaging(t *testing.T) {
	rows := []Row{{UlogID: 1, UlogMid: 1, UlogTime: 1700000000, Data: Item{Name: "视频A", Link: "/vod/1.html"}}}
	cfg := Config{
		Rows: rows,
		Paging: Paging{
			RecordTotal: 100, PageTotal: 10, PageCurrent: 2,
			PageURL: "/user/plays-PAGELINK.html", PageSp: "-",
			PagePrev: 1, PageNext: 3, PageNum: []int{1, 2, 3, 4, 5},
		},
	}
	out := renderCfg(t, cfg)
	for _, want := range []string{
		`class="pg member-pg member-pg--plays"`,
		`data-page-total="10" data-page-current="2"`,
		`data-page-url="/user/plays-PAGELINK.html" data-page-sp="-"`,
		`href="/user/plays.html" data-lang="string_home">首页</a>`,
		`href="/user/plays.html" data-lang="string_syy">上一页</a>`,
		`href="/user/plays-3.html" data-lang="string_xyy">下一页</a>`,
		`href="/user/plays-10.html" data-lang="string_last_page">尾页</a>`,
		`class="member-pg__num on" href="/user/plays-2.html">2</a>`,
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

// render: escaping (negative cases) -------------------------------------------

func TestRenderEscapesHostileData(t *testing.T) {
	hostileName := `<script>alert("x")</script>`
	hostileLink := `javascript:alert(1)`
	hostilePic := `x" onerror="alert(2)`
	hostileType := `<img src=x onerror=alert(3)>`
	rows := []Row{{
		UlogID:  1,
		UlogMid: 1,
		Data: Item{
			Link: hostileLink,
			Name: hostileName,
			Pic:  hostilePic,
			Type: ItemType{TypeName: hostileType},
		},
	}}
	out := render(t, rows)
	for _, hostile := range []string{hostileName, hostileLink, hostilePic, hostileType} {
		if strings.Contains(out, hostile) {
			t.Errorf("hostile payload not escaped/sanitized: %q:\n%s", hostile, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("hostile name must be HTML-escaped:\n%s", out)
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
}
