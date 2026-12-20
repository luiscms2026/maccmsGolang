package homeindex

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// sample returns a fully-populated homepage model with a pinned week (Wed
// 2026-12-16, so Monday=2026-12-14 and Sunday=2026-12-20).
func sample() Page {
	return Page{
		SiteName:        "看剧站",
		SiteDomain:      "aitv91test.example",
		Title:           "看剧站",
		Description:     "合成描述",
		Keywords:        "看剧,视频",
		Canonical:       "https://example.test/",
		Robots:          "index,follow",
		Lang:            "zh-Hans",
		Alternates:      []Alternate{{Lang: "zh-Hans", Href: "https://example.test/"}},
		HeroHotVods:     []HeroHotVod{{ID: 42, Name: "热播片"}},
		SuggestChips:    []SuggestChip{{Label: "大片", WD: "大片", Accent: true}},
		ResumeItems:     []ResumeItem{{ID: 1, Name: "第一集", Sid: 1, Nid: 2, Pct: 50, Position: 125}},
		Sections:        []Section{{Order: "hits", Title: "大家都在看", Sub: "今晚打开就能接上的热播片单", TypeID: "3", Items: []Item{{ID: 1, Name: "第一集", Pic: "/p/1.jpg", Remarks: "更新至12集", Year: 2024, Area: "中国大陆", VipExclusive: 1, Points: 10, Hits: "100"}}}},
		FriendLinks:     []FriendLink{{Name: "友站", URL: "https://friend.test/", Type: 0}},
		ChansCategories: []ChanCategory{{ID: 1, Name: "电影", Children: []ChanChild{{ID: 5, Name: "动作"}}}},
		ChansExcludeIDs: []int64{7, 9},
		Now:             time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC),
	}
}

// TestRenderNoJSFirstScreen asserts the homepage is a standalone document whose
// site name, SEO metadata and hero are server-rendered, with zero <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, sample())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="看剧,视频">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `hreflang="zh-Hans" href="https://example.test/"`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-hero__title">看剧站</h1>`) {
		t.Errorf("hero h1 site name missing:\n%s", got)
	}
	if !strings.Contains(got, `<em class="k-hero__brand-domain">aitv91test.example</em>`) {
		t.Errorf("brand domain missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts titles, cards, links and metadata are
// contextually escaped and unsafe URL schemes are neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  `合成 <首页> "标题" & 详情`,
		Title:     `合成 <首页> "标题" & 详情`,
		Canonical: "https://example.test/?a=1&b=2",
		HeroHotVods: []HeroHotVod{
			{ID: 1, Name: `第一 <b>集</b>`},
			{ID: 2, Name: `第二集 & 续集`},
		},
		Sections: []Section{{
			Order: "hits",
			Title: "大家在<b>看</b>",
			Items: []Item{
				{Name: "危险 <img>", Href: "javascript:alert(1)"},
				{Name: "带参数", Href: "/p/1?x=1&y=2"},
			},
		}},
	})

	const escapedTitle = "合成 &lt;首页&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<首页>") {
		t.Errorf("raw markup in title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>集</b>") {
		t.Errorf("embedded chip markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一 &lt;b&gt;集&lt;/b&gt;") {
		t.Errorf("escaped chip name missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
}

// TestRenderHeroChips asserts the hot-vod and suggest chips render with the
// v11 link shapes (url_play(id,1,1) and base + url-encoded word).
func TestRenderHeroChips(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		HeroHotVods: []HeroHotVod{
			{ID: 42, Name: "热播片"},
			{ID: 0, Name: "无ID", Href: "/custom"},
		},
		SuggestChips: []SuggestChip{
			{Label: "大片", WD: "大片", Accent: true},
			{Label: "普通", WD: "剧集"},
		},
	})

	if !strings.Contains(got, `<nav class="k-chips" data-k-home-hot data-k-home-hot-mode="vod" aria-label="热门影片">`) {
		t.Errorf("hot chips nav missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/42/1/1.html">热播片</a>`) {
		t.Errorf("hot-vod chip link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/custom">无ID</a>`) {
		t.Errorf("hot-vod chip explicit href missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="k-chips k-chips--sub" aria-label="推荐输入">`) {
		t.Errorf("suggest chips nav missing:\n%s", got)
	}
	// url.QueryEscape("大片") = "%E5%A4%A7%E7%89%87"
	if !strings.Contains(got, `href="/search?wd=%E5%A4%A7%E7%89%87" hx-boost="false" data-k-accent>`) {
		t.Errorf("accent suggest chip link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=%E5%89%A7%E9%9B%86" hx-boost="false">普通</a>`) {
		t.Errorf("plain suggest chip link missing:\n%s", got)
	}
	// The accent chip carries the v11 sparkle icon before the label.
	if !strings.Contains(got, `<path d="M12 3v4"/>`) {
		t.Errorf("accent sparkle icon missing:\n%s", got)
	}
}

// TestRenderResumeSection asserts the continue-watching rail renders cards with
// episode/time/progress, and the section is hidden when empty.
func TestRenderResumeSection(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		ResumeItems: []ResumeItem{
			{ID: 1, Name: "第一集", Sid: 1, Nid: 2, Pct: 50, Position: 125},
			{ID: 2, Name: "第二集", Sid: 2, Nid: 5, Ep: "第5话", Pct: 0, Position: 0},
		},
	})

	if !strings.Contains(got, `<section class="k-sec k-sec--resume" data-k-resume-sec>`) {
		t.Errorf("resume section missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/2.html" title="第一集"`) {
		t.Errorf("resume card link missing:\n%s", got)
	}
	if !strings.Contains(got, "第2集 · 上次看到") {
		t.Errorf("resume derived episode label missing:\n%s", got)
	}
	if !strings.Contains(got, "第5话 · 上次看到") {
		t.Errorf("resume explicit episode label missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>2:05</span>") {
		t.Errorf("resume time label missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>刚开始</span>") {
		t.Errorf("resume zero-position label missing:\n%s", got)
	}

	empty := render(t, Page{SiteName: "看剧站"})
	if !strings.Contains(empty, `<section class="k-sec k-sec--resume" data-k-resume-sec hidden>`) {
		t.Errorf("empty resume section must be hidden:\n%s", empty)
	}
	if !strings.Contains(empty, `<div class="k-resume" role="list" aria-label="继续观看" data-k-resume hidden>`) {
		t.Errorf("empty resume rail must be hidden:\n%s", empty)
	}
}

// TestRenderWeekCalendar asserts the "本周追剧" week calendar renders seven
// day cells from Monday, the range label, the today marker and day unit.
func TestRenderWeekCalendar(t *testing.T) {
	got := render(t, sample())

	if !strings.Contains(got, `<span class="k-sec__range">12月14日 – 12月20日</span>`) {
		t.Errorf("week range label missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-cal" data-k-cal hx-boost="false">`) {
		t.Errorf("calendar container missing:\n%s", got)
	}
	if n := strings.Count(got, `class="k-cal__day"`); n != 7 {
		t.Errorf("calendar must render 7 day cells, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `href="/updates?date=2026-12-16" data-k-cal-date="2026-12-16" data-today>`) {
		t.Errorf("today cell marker missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-cal__today">今</span>`) {
		t.Errorf("today label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-cal__dow">周一</span>`) {
		t.Errorf("Monday label missing:\n%s", got)
	}
	if !strings.Contains(got, "16<i>日</i>") {
		t.Errorf("day number + day unit missing:\n%s", got)
	}
}

// TestRenderCalendarChannels asserts the calendar channel columns render with
// the factory defaults when none are supplied.
func TestRenderCalendarChannels(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	for _, name := range []string{"电视剧", "电影", "综艺", "热播"} {
		if !strings.Contains(got, `<span class="k-chan__name">`+name+`</span>`) {
			t.Errorf("default calendar channel %q missing:\n%s", name, got)
		}
	}
	if !strings.Contains(got, `<div class="k-chan" data-k-cal-chan="series">`) {
		t.Errorf("series channel hook missing:\n%s", got)
	}
}

// TestRenderCalendarChannelsAttr asserts the v11 data-k-cal-channels static
// payload carries the resolved column key/name/more data (HTML-escaped at the
// attribute boundary by html/template).
func TestRenderCalendarChannelsAttr(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `data-k-cal-channels="[{`) {
		t.Errorf("data-k-cal-channels attribute missing:\n%s", got)
	}
	// html/template escapes JSON double quotes inside the attribute as &#34;.
	if !strings.Contains(got, `&#34;key&#34;:&#34;series&#34;`) {
		t.Errorf("data-k-cal-channels key data missing:\n%s", got)
	}
	if !strings.Contains(got, `&#34;more&#34;:&#34;/type/tv.html&#34;`) {
		t.Errorf("data-k-cal-channels more data missing:\n%s", got)
	}
}

// TestRenderComposerStatic asserts the hero composer renders the v11 static
// DOM hooks (chip, toolbar modes, quota, mic/send, panel footer) server-side.
func TestRenderComposerStatic(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-composer" data-k-composer data-k-composer-quota>`) {
		t.Errorf("composer shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-composer__chip" data-k-chip hidden>`) {
		t.Errorf("composer chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-k-chip-label>综合 · 快速</span>`) {
		t.Errorf("composer chip label missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-composer__toolbar">`) {
		t.Errorf("composer toolbar missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-composer-plus`) {
		t.Errorf("composer plus button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-mode-opt="quick" aria-checked="true" role="radio"`) {
		t.Errorf("composer quick mode radio missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-mode-opt="smart" aria-checked="false" role="radio"`) {
		t.Errorf("composer smart mode radio missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-composer__quota" data-k-quota-summary hidden aria-live="polite"></span>`) {
		t.Errorf("composer quota summary missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-composer__mic" data-k-voice-toggle`) {
		t.Errorf("composer mic button missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-composer__send"`) {
		t.Errorf("composer send button missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-composer__panel" data-k-composer-panel aria-hidden="true">`) {
		t.Errorf("composer panel missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-cmenu-img`) {
		t.Errorf("composer image foot button missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/midnight-theater" data-k-cmenu-midnight`) {
		t.Errorf("composer midnight foot link missing:\n%s", got)
	}
}

// TestRenderFeedRails asserts the feed rails carry the v11 data-k-rail-*
// attributes and the feed_section card structure (locks, heat, badge, meta).
func TestRenderFeedRails(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Sections: []Section{
			{Order: "hits", Title: "大家都在看", Sub: "今晚打开就能接上的热播片单", TypeID: "3",
				Items: []Item{{ID: 1, Name: "第一集", Pic: "/p/1.jpg", Remarks: "更新至12集", Year: 2024, Area: "中国大陆", VipExclusive: 1, Points: 10, Hits: "100"}}},
			{Order: "time", Title: "国产新剧", TypeID: "", Items: nil},
		},
	})

	if !strings.Contains(got, `data-k-rail="1" data-k-rail-page="1" data-k-rail-per="8" data-k-rail-order="hits" data-k-rail-tid="3" data-k-rail-more="0"`) {
		t.Errorf("watching rail attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-sec__title">大家都在看</h2>`) {
		t.Errorf("rail title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-sec__sub">今晚打开就能接上的热播片单</p>`) {
		t.Errorf("rail subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html" title="第一集"`) {
		t.Errorf("card link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-card__badge">更新至12集</span>`) {
		t.Errorf("card badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-card__lock k-card__lock--vip" title="会员专享">`) {
		t.Errorf("vip lock missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-card__lock k-card__lock--coins" title="需 10 金币">`) {
		t.Errorf("coins lock missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-card__heat-n">100</span>`) {
		t.Errorf("heat badge missing:\n%s", got)
	}
	if !strings.Contains(got, "<em>2024 · 中国大陆</em>") {
		t.Errorf("card meta line missing:\n%s", got)
	}
	// tid-empty rail must not emit data-k-rail-tid.
	if !strings.Contains(got, `data-k-rail-order="time" data-k-rail-more="0"`) {
		t.Errorf("tid-less rail attributes missing:\n%s", got)
	}
}

// TestRenderEmptyRails asserts an itemless rail still renders the v11
// <div class="k-cards" role="list"> wrapper with the empty placeholder inside.
func TestRenderEmptyRails(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Sections: []Section{{Order: "time", Title: "国产新剧"}},
	})

	if !strings.Contains(got, `<div class="k-cards" role="list">`) {
		t.Errorf("empty rail k-cards wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-cards__empty k-rail-empty" role="status">没有数据</p>`) {
		t.Errorf("empty rail placeholder missing:\n%s", got)
	}
}

// TestRenderFriendLinks asserts the friend-link section sanitizes URLs and
// switches to a logo link for type 1 entries.
func TestRenderFriendLinks(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		FriendLinks: []FriendLink{
			{Name: "友站", URL: "https://friend.test/"},
			{Name: "相对", URL: "/rel"},
			{Name: "危险", URL: "javascript:alert(1)"},
			{Name: "带图", URL: "https://logo.test/", Logo: "/l.png", Type: 1},
			{Name: "空白图", URL: "https://blank.test/", Logo: "   ", Type: 1},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title" id="k-links-title">友情链接</h2>`) {
		t.Errorf("friend-link title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-links__a" href="https://friend.test/" title="友站" target="_blank" rel="noopener">友站</a>`) {
		t.Errorf("friend-link text link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-links__a" href="/rel" title="相对"`) {
		t.Errorf("friend-link relative link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-links__a" href="#" title="危险"`) {
		t.Errorf("unsafe friend-link scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-links__a k-links__a--logo" href="https://logo.test/" title="带图" target="_blank" rel="noopener"><img src="/l.png" alt="带图" loading="lazy"></a>`) {
		t.Errorf("friend-link logo variant missing:\n%s", got)
	}
	// Whitespace-only logo must fall back to a text link (v11 _lo = trim).
	if !strings.Contains(got, `<a class="k-links__a" href="https://blank.test/" title="空白图" target="_blank" rel="noopener">空白图</a>`) {
		t.Errorf("whitespace-only logo must render as text link:\n%s", got)
	}
}

// TestRenderChannelsJSON asserts the bottom channel rows carry the v11
// data-k-chans / data-k-chans-exclude payloads.
func TestRenderChannelsJSON(t *testing.T) {
	got := render(t, sample())

	if !strings.Contains(got, `<div class="k-catrows" data-k-chans=`) {
		t.Errorf("k-catrows container missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-chans-exclude='[7,9]'`) {
		t.Errorf("chans exclude payload missing:\n%s", got)
	}
	if !strings.Contains(got, "电影") || !strings.Contains(got, "动作") {
		t.Errorf("chans category names missing from payload:\n%s", got)
	}
	if !strings.Contains(got, `data-k-empty-text="没有数据"`) {
		t.Errorf("empty text attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-end-text="没有更多了"`) {
		t.Errorf("end text attribute missing:\n%s", got)
	}
}

// TestRenderPlaceholderURL asserts the built-in placeholder poster uses the v11
// asset() shape (/theme/kanju/asset/images/placeholder/poster-1.svg), not the
// pre-asset path that 404s.
func TestRenderPlaceholderURL(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		ResumeItems: []ResumeItem{
			{ID: 1, Name: "无封面", Sid: 1, Nid: 1},
		},
		Sections: []Section{{
			Order: "time",
			Title: "国产新剧",
			Items: []Item{{ID: 2, Name: "无图"}},
		}},
	})

	const want = "/theme/kanju/asset/images/placeholder/poster-1.svg"
	if !strings.Contains(got, want) {
		t.Errorf("placeholder poster URL %q missing:\n%s", want, got)
	}
	if strings.Contains(got, "/theme/kanju/images/placeholder/") {
		t.Errorf("pre-asset placeholder path must not be emitted:\n%s", got)
	}
	// The calendar data-k-ph hook and resume/feed card images all use the URL.
	if n := strings.Count(got, want); n < 3 {
		t.Errorf("placeholder URL should appear in resume + calendar + feed card, got %d occurrences:\n%s", n, got)
	}
}

// TestRenderSliceLimits asserts the v11 explicit slice ceilings (hero hot ≤12,
// resume ≤6, each rail ≤8) are enforced at render time.
func TestRenderSliceLimits(t *testing.T) {
	hot := make([]HeroHotVod, 15)
	for i := range hot {
		hot[i] = HeroHotVod{ID: int64(i + 1), Name: "热" + strconv.Itoa(i+1)}
	}
	resume := make([]ResumeItem, 8)
	for i := range resume {
		resume[i] = ResumeItem{ID: int64(i + 1), Name: "续" + strconv.Itoa(i+1)}
	}
	items := make([]Item, 10)
	for i := range items {
		items[i] = Item{ID: int64(i + 1), Name: "片" + strconv.Itoa(i+1)}
	}

	got := render(t, Page{
		SiteName:    "看剧站",
		HeroHotVods: hot,
		ResumeItems: resume,
		Sections:    []Section{{Order: "time", Title: "国产新剧", TypeID: "3", Items: items}},
	})

	if strings.Contains(got, "热13</a>") {
		t.Errorf("hero hot-vods must be truncated to 12:\n%s", got)
	}
	if !strings.Contains(got, "热12</a>") {
		t.Errorf("12th hero hot-vod should render:\n%s", got)
	}
	if strings.Contains(got, `title="续7"`) {
		t.Errorf("resume items must be truncated to 6:\n%s", got)
	}
	if !strings.Contains(got, `title="续6"`) {
		t.Errorf("6th resume item should render:\n%s", got)
	}
	if strings.Contains(got, `title="片9"`) {
		t.Errorf("feed rail items must be truncated to 8:\n%s", got)
	}
	if !strings.Contains(got, `title="片8"`) {
		t.Errorf("8th feed card should render:\n%s", got)
	}
}

// TestDocumentTitleFallback locks the v11 homepage title block (site.name).
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "站A", Title: "自定义"}).DocumentTitle(); got != "自定义" {
		t.Errorf("DocumentTitle with Title = %q, want 自定义", got)
	}
	if got := (Page{SiteName: "站A"}).DocumentTitle(); got != "站A" {
		t.Errorf("DocumentTitle fallback = %q, want 站A", got)
	}
}

// TestHeroHotVodHrefOr locks the hot-vod chip link shape.
func TestHeroHotVodHrefOr(t *testing.T) {
	if got := (HeroHotVod{ID: 42}).HrefOr(); got != "/play/42/1/1.html" {
		t.Errorf("HrefOr = %q, want /play/42/1/1.html", got)
	}
	if got := (HeroHotVod{ID: 42, Href: "/x"}).HrefOr(); got != "/x" {
		t.Errorf("HrefOr with explicit Href = %q, want /x", got)
	}
}

// TestSuggestChipHrefOr locks the suggest-chip link (base + url-encoded wd).
func TestSuggestChipHrefOr(t *testing.T) {
	if got := (SuggestChip{WD: "大片"}).HrefOr(""); got != "/search?wd=%E5%A4%A7%E7%89%87" {
		t.Errorf("HrefOr = %q, want /search?wd=%%E5%%A4%%A7%%E7%%89%%87", got)
	}
	if got := (SuggestChip{WD: "a b"}).HrefOr("/ai-chat?wd="); got != "/ai-chat?wd=a+b" {
		t.Errorf("HrefOr with base = %q, want /ai-chat?wd=a+b", got)
	}
}

// TestResumeItemHelpers locks the resume card helpers.
func TestResumeItemHelpers(t *testing.T) {
	if got := (ResumeItem{ID: 5, Sid: 2, Nid: 3}).HrefOr(); got != "/play/5/2/3.html" {
		t.Errorf("Resume HrefOr = %q, want /play/5/2/3.html", got)
	}
	if got := (ResumeItem{Nid: 4}).EpOr(); got != "第4集" {
		t.Errorf("EpOr derived = %q, want 第4集", got)
	}
	if got := (ResumeItem{Ep: "第7话"}).EpOr(); got != "第7话" {
		t.Errorf("EpOr explicit = %q, want 第7话", got)
	}
	if got := (ResumeItem{Position: 125}).TimeLabel(); got != "2:05" {
		t.Errorf("TimeLabel = %q, want 2:05", got)
	}
	if got := (ResumeItem{}).TimeLabel(); got != "刚开始" {
		t.Errorf("TimeLabel zero = %q, want 刚开始", got)
	}
}

// TestItemHelpers locks the feed-card helpers.
func TestItemHelpers(t *testing.T) {
	it := Item{ID: 9, Name: "片名", PicThumb: "/t.jpg", Remarks: "更新至3集", Year: 2023, Area: "美国", VipExclusive: 1, PointsPlay: 5}
	if got := it.Poster(); got != "/t.jpg" {
		t.Errorf("Poster = %q, want /t.jpg", got)
	}
	if got := it.CardHref(); got != "/play/9/1/1.html" {
		t.Errorf("CardHref = %q, want /play/9/1/1.html", got)
	}
	if got := it.Meta(); got != "2023 · 美国" {
		t.Errorf("Meta = %q, want 2023 · 美国", got)
	}
	if !it.HasVip() {
		t.Errorf("HasVip should be true")
	}
	if got := it.CoinPrice(); got != 5 {
		t.Errorf("CoinPrice = %d, want 5", got)
	}
	if got := (Item{Name: "x", Remarks: "r"}).Meta(); got != "r" {
		t.Errorf("Meta badge fallback = %q, want r", got)
	}
}

// TestFriendLinkHrefOr locks the friend-link URL sanitization.
func TestFriendLinkHrefOr(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://a.test/", "https://a.test/"},
		{"http://a.test/", "http://a.test/"},
		{"//a.test/x", "//a.test/x"},
		{"/rel", "/rel"},
		{"javascript:alert(1)", "#"},
		{"data:text/html,x", "#"},
		{"", "#"},
	}
	for _, c := range cases {
		if got := (FriendLink{URL: c.in}).HrefOr(); got != c.want {
			t.Errorf("HrefOr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFriendLinkLogo locks the v11 logo handling (trim + whitespace-empty).
func TestFriendLinkLogo(t *testing.T) {
	if got := (FriendLink{Logo: "  /l.png  ", Type: 1}).LogoOr(); got != "/l.png" {
		t.Errorf("LogoOr = %q, want /l.png", got)
	}
	if (FriendLink{Logo: "   ", Type: 1}).HasLogo() {
		t.Errorf("whitespace-only logo must not report a logo")
	}
	if !(FriendLink{Logo: "/l.png", Type: 1}).HasLogo() {
		t.Errorf("type 1 with logo should report a logo")
	}
	if (FriendLink{Logo: "/l.png", Type: 0}).HasLogo() {
		t.Errorf("type 0 must not render a logo")
	}
}

// TestSectionMore locks the data-k-rail-more semantics: the watching rail
// depends only on card count; the five content rails additionally require a
// positive single category id (v11 (_tids.<key> > 0 and len >= _rail_per)).
func TestSectionMore(t *testing.T) {
	full := make([]Item, DefaultRailPer)

	if got := (Section{Items: full, Watching: true}).More(); got != "1" {
		t.Errorf("watching rail with full page = %q, want 1", got)
	}
	if got := (Section{Items: full, TypeID: "3"}).More(); got != "1" {
		t.Errorf("content rail with tid + full page = %q, want 1", got)
	}
	if got := (Section{Items: full, TypeID: ""}).More(); got != "0" {
		t.Errorf("content rail with empty tid + full page = %q, want 0", got)
	}
	if got := (Section{Items: full, TypeID: "0"}).More(); got != "0" {
		t.Errorf("content rail with zero tid + full page = %q, want 0", got)
	}
	if got := (Section{}).More(); got != "0" {
		t.Errorf("empty rail = %q, want 0", got)
	}
}

// TestCalChannelsOrDefault locks the v11 factory calendar columns and the
// standard-key name override.
func TestCalChannelsOrDefault(t *testing.T) {
	got := (Page{}).CalChannelsOr()
	if len(got) != 4 || got[0].Key != "series" || got[3].Key != "hits" {
		t.Errorf("default calendar columns wrong: %+v", got)
	}
	// A standard key supplied with a custom name is overridden by cal_col_*.
	if got := (Page{CalChannels: []CalChannel{{Key: "series", Name: "自定义"}}}).CalChannelsOr(); len(got) != 1 || got[0].Name != "电视剧" {
		t.Errorf("standard-key name override wrong: %+v", got)
	}
	// A custom key keeps its own name.
	if got := (Page{CalChannels: []CalChannel{{Key: "anime", Name: "动漫"}}}).CalChannelsOr(); len(got) != 1 || got[0].Name != "动漫" {
		t.Errorf("custom-key name not preserved: %+v", got)
	}
	if got := (Page{CalChannels: []CalChannel{{Key: "x"}}}).CalChannelsOr(); len(got) != 1 {
		t.Errorf("explicit calendar columns not preserved: %+v", got)
	}
}

// TestWeekMondayTimezone asserts the week start is computed in the local
// timezone (not UTC-aligned), matching v11's local "now".
func TestWeekMondayTimezone(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*60*60)
	// 2026-12-16 02:00 +08:00 (a Tuesday) — its Monday is 2026-12-14 00:00 +08.
	ts := time.Date(2026, 12, 16, 2, 0, 0, 0, loc)
	got := weekMonday(ts)
	if got.Year() != 2026 || got.Month() != 12 || got.Day() != 14 {
		t.Errorf("weekMonday = %v, want 2026-12-14 in %v", got, loc)
	}
	if got.Location() != loc {
		t.Errorf("weekMonday location = %v, want %v", got.Location(), loc)
	}
	// UTC location still yields the same Monday for a UTC timestamp.
	utc := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	if got := weekMonday(utc); got.Day() != 14 {
		t.Errorf("weekMonday(UTC) = %v, want day 14", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:          "看剧站",
		SiteDomain:        "d.example",
		Title:             "首页",
		Description:       "描述",
		Keywords:          "kw",
		Canonical:         "https://example.test/",
		Robots:            "index,follow",
		Lang:              "zh-Hans",
		Alternates:        []Alternate{{Lang: "zh-Hans", Href: "https://example.test/"}},
		BrandLabel:        "品牌域名",
		SearchPlaceholder: "搜",
		SearchBase:        "/ai-chat?wd=",
		HeroHotVods:       []HeroHotVod{{ID: 42, Name: "热"}},
		SuggestChips:      []SuggestChip{{Label: "大片", WD: "大片", Accent: true}},
		ResumeItems:       []ResumeItem{{ID: 1, Name: "n", Pct: 10}},
		CalChannels:       []CalChannel{{Key: "movie", Name: "电影", More: "/type/movie.html"}},
		Sections:          []Section{{Order: "hits", Title: "t", TypeID: "3", Watching: true, Items: []Item{{ID: 1, Name: "x", Hits: "9"}}}},
		FriendLinks:       []FriendLink{{Name: "f", URL: "https://f.test/"}},
		ChansCategories:   []ChanCategory{{ID: 1, Name: "电影", Mid: 1, Children: []ChanChild{{ID: 5, Name: "动作", Mid: 1}}}},
		ChansExcludeIDs:   []int64{7},
		EmptyText:         "空",
		EndText:           "到底了",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), `"now"`) {
		t.Errorf("Now must never be serialized: %s", b)
	}
	if !strings.Contains(string(b), `"watching":true`) {
		t.Errorf("watching flag must be serialized: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONMinimalOmitted locks the omitempty behaviour for a bare page.
func TestPageJSONMinimalOmitted(t *testing.T) {
	b, err := json.Marshal(Page{SiteName: "站"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"站"}`
	if string(b) != want {
		t.Errorf("minimal marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTemplateName locks the embedded template lookup name.
func TestTemplateName(t *testing.T) {
	if pageTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want index.html", pageTmpl.Name())
	}
	if pageTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(index.html) is nil")
	}
}
