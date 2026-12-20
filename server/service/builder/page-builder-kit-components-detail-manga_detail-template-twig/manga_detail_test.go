package mangadetail

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func renderString(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// fullManga returns a Config with a rich manga object, vertical category cover,
// image/play resolvers, one source line with two chapters, fav/like state and
// the three ad slots filled with a marker so their verbatim placement is
// observable.
func fullManga() Config {
	id := int64(7)
	return Config{
		Props: DefaultProps(),
		Manga: Manga{
			ID:       id,
			TypeID:   3,
			Pic:      "uploads/manga/pic.jpg",
			Name:     "测试漫画",
			Blurb:    "<p>短简介</p>",
			Content:  "<div class=\"rich\">正文内容</div>",
			Class:    "热血,冒险",
			Tag:      "冒险,完结",
			TypeName: "热血",
			Hits:     12345,
			HitsWeek: 678,
			Author:   "某作者",
			Remarks:  "共120话",
			Time:     time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC).Unix(),
			PageList: []Group{
				{
					SID:      1,
					From:     "srcA",
					FromName: "源A",
					Episodes: []Episode{
						{NID: 1, Name: "第1话"},
						{NID: 2, Name: "第2话"},
					},
				},
			},
		},
		HomePath:      "/",
		MangaIndexURL: "/manga",
		TypeURL:       "/type/3",
		ModuleLabel:   ModuleLabel{Name: "漫画", Lang: "string_manga"},
		FavID:         9,
		LikeID:        0,
		LikeCount:     42,
		PathTpl:       "/theme/",
		Resolvers: &Resolvers{
			Cover: func(typeID int) *TypeCover {
				return &TypeCover{Ratio: "3-4", W: 3, H: 4, Orient: OrientVertical}
			},
			ImgURL: func(s string) string { return "https://cdn.example.com/" + s },
			PlayURL: func(sid, nid int) string {
				return DefaultPlayURL(id, sid, nid)
			},
		},
		Ads: Ads{
			Icon1:   `<div class="ads-icon1-marker" data-slot="icon1"></div>`,
			All:     `<div class="ads-all-marker" data-slot="all"></div>`,
			Banner1: `<div class="ads-banner1-marker" data-slot="banner1"></div>`,
		},
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "manga_detail" {
		t.Fatalf("ID = %q, want manga_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_manga_detail" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("category/kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatal("Palette must be false")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "detail" {
		t.Fatalf("PageTypes = %v, want [detail]", m.Context.PageTypes)
	}
	// v11 component.json context.requires is an empty array.
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestComponentJSONRequiresEmptyArray(t *testing.T) {
	b, err := json.Marshal(Component())
	if err != nil {
		t.Fatalf("marshal Component: %v", err)
	}
	if !strings.Contains(string(b), `"requires":[]`) {
		t.Errorf("Component JSON must marshal requires as [], got: %s", b)
	}
	if strings.Contains(string(b), `"requires":null`) {
		t.Errorf("Component JSON must not marshal requires as null: %s", b)
	}
}

func TestSchemaMatchesComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("Schema has %d props, want 4", len(s))
	}
	sc := s["show_chapters"]
	if sc.Type != "boolean" || sc.Trait != "show_chapters" || sc.Default != true {
		t.Fatalf("show_chapters = %+v", sc)
	}
	si := s["show_intro"]
	if si.Type != "boolean" || si.Trait != "show_intro" || si.Default != true {
		t.Fatalf("show_intro = %+v", si)
	}
	card := s["card"]
	if card.Type != "enum" || card.Trait != "card" || card.Default != CardPosterV {
		t.Fatalf("card = %+v", card)
	}
	if len(card.Values) != 2 || card.Values[0] != CardPosterH || card.Values[1] != CardPosterV {
		t.Fatalf("card values = %v", card.Values)
	}
	ratio := s["ratio"]
	if ratio.Type != "string" || ratio.Trait != "cover_ratio" || ratio.Default != SchemaRatioDefault {
		t.Fatalf("ratio = %+v", ratio)
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.ShowChapters == nil || !*p.ShowChapters {
		t.Fatalf("ShowChapters = %v, want true", p.ShowChapters)
	}
	if p.ShowIntro == nil || !*p.ShowIntro {
		t.Fatalf("ShowIntro = %v, want true", p.ShowIntro)
	}
	if p.Card != CardPosterV {
		t.Fatalf("Card = %q, want poster-v", p.Card)
	}
	if p.Ratio != DefaultRatio {
		t.Fatalf("Ratio = %q, want %q", p.Ratio, DefaultRatio)
	}
}

func TestDefaultPlayURL(t *testing.T) {
	if got := DefaultPlayURL(7, 1, 1); got != "/manga/7/1/1.html" {
		t.Fatalf("DefaultPlayURL(7,1,1) = %q, want /manga/7/1/1.html", got)
	}
	if got := DefaultPlayURL(7, 1, 2); got != "/manga/7/1/2.html" {
		t.Fatalf("DefaultPlayURL(7,1,2) = %q, want /manga/7/1/2.html", got)
	}
	// v11 mac_url_manga_play clamps sid/nid to >= 1.
	if got := DefaultPlayURL(7, 0, -3); got != "/manga/7/1/1.html" {
		t.Fatalf("DefaultPlayURL(7,0,-3) = %q, want /manga/7/1/1.html", got)
	}
}

func TestRenderEmptyMangaID(t *testing.T) {
	got := renderString(t, Config{Manga: Manga{ID: 0}})
	if strings.TrimSpace(got) != "" {
		t.Fatalf("manga_id=0 must render nothing, got %q", got)
	}
}

func TestRenderFullDetail(t *testing.T) {
	got := renderString(t, fullManga())

	for _, want := range []string{
		`class="pb-manga-detail cinema-stage pb-cover pb-cover--poster-v pb-cover--ratio-3-4"`,
		`data-component="manga_detail"`,
		`data-mac-manga-id="7"`,
		// breadcrumb
		`<a href="/" data-lang="string_home">首页</a>`,
		`<a href="/manga" data-lang="string_manga">漫画</a>`,
		`<a href="/type/3">热血</a>`,
		`<span class="media-hero__crumb-cur">测试漫画</span>`,
		// poster
		`src="https://cdn.example.com/uploads/manga/pic.jpg"`,
		`alt="测试漫画"`,
		// title + type tag (raw TypeName "热血" trimmed == type_name, so the
		// keyword tags must NOT re-list it)
		`<h1 class="media-hero__title">测试漫画</h1>`,
		`<a class="media-hero__tag media-hero__tag--type" href="/type/3">热血</a>`,
		`<span class="media-hero__tag media-hero__tag--keyword">冒险</span>`,
		`<span class="media-hero__tag media-hero__tag--keyword">完结</span>`,
		// stats
		`<li class="media-hero__stat media-hero__stat--hits">`,
		`<em>12345</em>`,
		`data-lang="string_stat_reads">阅读`,
		`<li class="media-hero__stat media-hero__stat--week">`,
		`<em>678</em>`,
		`data-lang="string_stat_week_rank">周榜`,
		// meta: date + author + chapter remark
		`data-lang="string_updated_prefix">更新</span> 2026-01-15`,
		`<span>某作者</span>`,
		`<span data-lang="manga_remarks_chapter_total" data-lang-arg="120">共120话</span>`,
		// intro line (plain_text of blurb)
		`<p class="media-hero__desc">短简介</p>`,
		// read button + play icon (img mode)
		`data-mac-manga-read-btn`,
		`class="ts-icon ts-icon--img ts-icon--play media-hero__play-ico"`,
		`src="/theme/page-builder-components/manga_detail/icons/play.svg"`,
		`data-lang="manga_read_now"`,
		// fav (id 9) + like (id 0, count 42)
		`data-uid="9"`,
		`data-lang="string_isfav">已收藏`,
		`data-lang="string_stat_likes">点赞`,
		`<em class="mac_ulog_count">42</em>`,
		// ad slots verbatim
		`<div class="ads-icon1-marker" data-slot="icon1"></div>`,
		`<div class="ads-all-marker" data-slot="all"></div>`,
		`<div class="ads-banner1-marker" data-slot="banner1"></div>`,
		// chapters (default play URL carries the .html suffix)
		`<section class="media-panel media-panel--cinema pb-manga-detail__eps" id="media-eps">`,
		`data-lang="string_manga_chapter">章节`,
		`data-sid="1"`,
		`<div class="pb-manga-detail__eps-from">源A</div>`,
		`data-nid="1"`,
		`<a href="/manga/7/1/1.html">第1话</a>`,
		`<a href="/manga/7/1/2.html">第2话</a>`,
		// intro section (raw content)
		`<section class="media-panel media-panel--cinema pb-manga-detail__intro" id="media-intro">`,
		`data-lang="string_play_jj">简介`,
		`<div class="media-panel__body prose"><div class="rich">正文内容</div></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render missing %q", want)
		}
	}

	// keyword tags exclude the type name (热血) but merge class+tag and dedupe
	// 冒险 (present in both class and tag).
	if strings.Contains(got, `<span class="media-hero__tag media-hero__tag--keyword">热血</span>`) {
		t.Error("keyword tags must not re-list the type name")
	}
	if n := strings.Count(got, "media-hero__tag--keyword"); n != 2 {
		t.Errorf("keyword tag count = %d, want 2 (冒险/完结, deduped)", n)
	}
}

// TestRenderTagSliceOrder locks the v11 slicing order: class_tags is sliced to
// the first 4 RAW elements BEFORE trimming/filtering, so a later element must
// not backfill a slot emptied by the type-name/empty filter.
func TestRenderTagSliceOrder(t *testing.T) {
	cfg := fullManga()
	cfg.Manga.Class = "热血,,a,b,c"
	cfg.Manga.Tag = ""
	cfg.Manga.TypeName = "热血"
	got := renderString(t, cfg)

	// raw split = [热血, "", a, b, c]; slice(0,4) = [热血, "", a, b]; after
	// trim/filter (drop 热血==type name, drop ""), tags = [a, b] — NOT [a, b, c].
	for _, want := range []string{
		`<span class="media-hero__tag media-hero__tag--keyword">a</span>`,
		`<span class="media-hero__tag media-hero__tag--keyword">b</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("tag slice render missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `media-hero__tag--keyword">c</span>`) {
		t.Errorf("c must be dropped by slice(0,4) before filtering:\n%s", got)
	}
	if n := strings.Count(got, "media-hero__tag--keyword"); n != 2 {
		t.Errorf("keyword tag count = %d, want 2 (a/b)", n)
	}
}

func TestRenderCoverFromTypeCover(t *testing.T) {
	base := fullManga()

	// horizontal cover overrides card/ratio with poster-h + landscape.
	h := base
	h.Resolvers.Cover = func(int) *TypeCover {
		return &TypeCover{Ratio: "16-9", W: 16, H: 9, Orient: OrientHorizontal}
	}
	if got := renderString(t, h); !strings.Contains(got,
		`class="pb-manga-detail cinema-stage pb-cover pb-cover--poster-h pb-cover--ratio-16-9 pb-cover--landscape"`) {
		t.Errorf("horizontal cover classes wrong:\n%s", got)
	}

	// no cover resolver: fall back to props card/ratio (poster-v / 3-4).
	n := base
	n.Resolvers.Cover = nil
	if got := renderString(t, n); !strings.Contains(got,
		`class="pb-manga-detail cinema-stage pb-cover pb-cover--poster-v pb-cover--ratio-3-4"`) {
		t.Errorf("props fallback cover classes wrong:\n%s", got)
	}

	// custom ratio "20-29" (a known token) changes the ratio class only.
	c := base
	c.Resolvers.Cover = nil
	c.Props.Ratio = "20-29"
	if got := renderString(t, c); !strings.Contains(got, "pb-cover--ratio-20-29") {
		t.Errorf("custom ratio class missing:\n%s", got)
	}
}

// TestRenderCardWithoutRatio locks v11 `{% elseif p.card is not defined %}`:
// when card is present but ratio is absent, ratio stays "default" (not "3-4"),
// so poster-h resolves to the landscape "default" frame.
func TestRenderCardWithoutRatio(t *testing.T) {
	cfg := fullManga()
	cfg.Resolvers.Cover = nil
	cfg.Props = Props{Card: CardPosterH, ShowChapters: boolPtr(true), ShowIntro: boolPtr(true)}
	got := renderString(t, cfg)

	if !strings.Contains(got, `class="pb-manga-detail cinema-stage pb-cover pb-cover--poster-h pb-cover--landscape"`) {
		t.Errorf("card without ratio must yield poster-h + landscape (ratio default):\n%s", got)
	}
	if strings.Contains(got, "pb-cover--ratio-3-4") {
		t.Errorf("card present + ratio absent must NOT backfill 3-4:\n%s", got)
	}
}

func TestRenderNoFirstChapter(t *testing.T) {
	cfg := fullManga()
	cfg.Manga.PageList = nil
	got := renderString(t, cfg)

	for _, forbidden := range []string{
		`data-mac-manga-read-btn`,
		`media-hero__poster-play`,
		`data-mac-manga-read-progress`,
		`is-playable`,
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("no-chapter render must not contain %q", forbidden)
		}
	}
	if !strings.Contains(got, `href="javascript:;" tabindex="-1"`) {
		t.Errorf("poster should fall back to javascript:; without chapters:\n%s", got)
	}
	if strings.Contains(got, "media-eps") {
		t.Error("chapter panel must be absent without chapters")
	}
}

func TestRenderTogglesOff(t *testing.T) {
	cfg := fullManga()
	cfg.Props.ShowChapters = boolPtr(false)
	cfg.Props.ShowIntro = boolPtr(false)
	got := renderString(t, cfg)
	if strings.Contains(got, "media-eps") {
		t.Error("show_chapters=false must omit the chapter panel")
	}
	if strings.Contains(got, "media-intro") {
		t.Error("show_intro=false must omit the intro panel")
	}
}

// TestRenderZeroStringFalsy locks Twig `{% if %}` truthiness: the literal "0"
// is falsy, so author/remarks are dropped and a "0" content yields no intro.
func TestRenderZeroStringFalsy(t *testing.T) {
	cfg := fullManga()
	cfg.Manga.Author = "0"
	cfg.Manga.Remarks = "0"
	got := renderString(t, cfg)

	if strings.Contains(got, `<span>0</span>`) {
		t.Errorf("author/remarks '0' must be dropped (falsy):\n%s", got)
	}

	// content "0" -> {% if show_intro and obj.manga_content %} is false.
	c := fullManga()
	c.Manga.Content = "0"
	gotIntro := renderString(t, c)
	if strings.Contains(gotIntro, "media-intro") {
		t.Errorf("manga_content '0' must omit the intro panel:\n%s", gotIntro)
	}
	// the hero intro line still comes from blurb (non-empty).
	if !strings.Contains(gotIntro, `短简介`) {
		t.Errorf("hero intro line should still use blurb:\n%s", gotIntro)
	}
}

func TestRenderIntroTruncation(t *testing.T) {
	cfg := fullManga()
	long := strings.Repeat("字", 250)
	cfg.Manga.Blurb = ""
	cfg.Manga.Content = "<p>" + long + "</p>"
	got := renderString(t, cfg)
	want := "<p class=\"media-hero__desc\">" + strings.Repeat("字", 200) + "…</p>"
	if !strings.Contains(got, want) {
		t.Errorf("intro desc not truncated to 200 runes + ellipsis")
	}
}

func TestRenderChapterRemarkFallback(t *testing.T) {
	cfg := fullManga()
	cfg.Manga.Remarks = "连载中"
	got := renderString(t, cfg)
	if !strings.Contains(got, `<span>连载中</span>`) {
		t.Errorf("non-chapter-count remark must render as plain text, got:\n%s", got)
	}
	if strings.Contains(got, "manga_remarks_chapter_") {
		t.Error("non-matching remark must not get a chapter_remarks data-lang key")
	}
}

func TestRenderEscapesTitleAndTag(t *testing.T) {
	cfg := fullManga()
	cfg.Manga.Name = `<script>alert("x")</script>`
	cfg.Manga.Tag = `<img src=x onerror=alert(1)>`
	got := renderString(t, cfg)

	if strings.Contains(got, `<script>alert`) {
		t.Error("manga name must be HTML-escaped in the title")
	}
	if strings.Contains(got, `<img src=x`) {
		t.Error("manga tag must be HTML-escaped in the keyword list")
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Error("escaped title not found")
	}
}

func TestRenderNoTemplateArtifacts(t *testing.T) {
	got := renderString(t, fullManga())
	for _, forbidden := range []string{"{{", "{%", "<?", "}}", "%}"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("render must not contain template artifact %q", forbidden)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	first := renderString(t, fullManga())
	for i := 0; i < 3; i++ {
		if got := renderString(t, fullManga()); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestValidateCardEnum(t *testing.T) {
	if err := (Props{Card: "poster-h"}).Validate(); err != nil {
		t.Fatalf("valid card rejected: %v", err)
	}
	if err := (Props{Card: "banner"}).Validate(); err == nil {
		t.Fatal("invalid card must be rejected")
	}
}

func TestNormalizePropsDefaults(t *testing.T) {
	p := (Props{}).Normalize()
	if p.ShowChapters == nil || !*p.ShowChapters {
		t.Fatal("nil ShowChapters must default to true")
	}
	if p.ShowIntro == nil || !*p.ShowIntro {
		t.Fatal("nil ShowIntro must default to true")
	}
	if p.Card != CardPosterV {
		t.Fatalf("empty Card = %q, want poster-v", p.Card)
	}
	if p.Ratio != DefaultRatio {
		t.Fatalf("empty Ratio = %q, want %q", p.Ratio, DefaultRatio)
	}

	// explicit false is preserved.
	f := boolPtr(false)
	if got := (Props{ShowChapters: f}).Normalize().ShowChapters; got == nil || *got {
		t.Fatal("explicit false ShowChapters must be preserved")
	}

	// card present + ratio absent: ratio stays empty (macro "default").
	cp := (Props{Card: CardPosterH}).Normalize()
	if cp.Card != CardPosterH {
		t.Fatalf("Card = %q, want poster-h", cp.Card)
	}
	if cp.Ratio != "" {
		t.Fatalf("card present + ratio absent: Ratio = %q, want empty", cp.Ratio)
	}
}

func TestPhpTruthy(t *testing.T) {
	for _, falsy := range []string{"", "0"} {
		if phpTruthy(falsy) {
			t.Errorf("phpTruthy(%q) = true, want false", falsy)
		}
	}
	for _, truthy := range []string{"0.0", "00", "x", " 0 "} {
		if !phpTruthy(truthy) {
			t.Errorf("phpTruthy(%q) = false, want true", truthy)
		}
	}
}

func TestTxtMerge(t *testing.T) {
	if got := txtMerge("热血,冒险", "冒险,完结"); got != "热血,冒险,完结" {
		t.Fatalf("txtMerge = %q", got)
	}
	if got := txtMerge("热血", ""); got != "热血" {
		t.Fatalf("txtMerge(empty) = %q", got)
	}
	if got := txtMerge("", ""); got != "" {
		t.Fatalf("txtMerge(empty,empty) = %q", got)
	}
}

func TestChapterRemark(t *testing.T) {
	cases := []struct {
		in, lang, arg string
		ok            bool
	}{
		{"共120话", "manga_remarks_chapter_total", "120", true},
		{"更新至56话", "manga_remarks_chapter_upto", "56", true},
		{"连载至99话", "manga_remarks_chapter_serial", "99", true},
		{"连载中", "", "", false},
		{"共abc话", "", "", false},
	}
	for _, c := range cases {
		lang, arg, ok := chapterRemark(c.in)
		if ok != c.ok || lang != c.lang || arg != c.arg {
			t.Errorf("chapterRemark(%q) = (%q,%q,%v), want (%q,%q,%v)", c.in, lang, arg, ok, c.lang, c.arg, c.ok)
		}
	}
}

func TestPlainText(t *testing.T) {
	if got := plainText("<p>a &amp; b</p><!--c-->"); got != "a & b" {
		t.Fatalf("plainText = %q", got)
	}
	if got := plainText("x\u00A0y\u3000z"); got != "x y z" {
		t.Fatalf("plainText(space folding) = %q", got)
	}
}
