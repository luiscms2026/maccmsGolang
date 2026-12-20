package voddetailtemplate

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_card_enum", testValidate)
	t.Run("normalize_default_chain", testNormalize)
	t.Run("render_positive_full", testRenderFull)
	t.Run("render_negative_zero_vod_id", testRenderZeroVodID)
	t.Run("render_negative_minimal", testRenderMinimal)
	t.Run("render_negative_show_intro_false", testRenderShowIntroFalse)
	t.Run("render_cover_override", testRenderCoverOverride)
	t.Run("render_episodes_play", testRenderEpisodesPlay)
	t.Run("render_episodes_multi_group_titles", testRenderEpisodesMultiGroup)
	t.Run("render_episodes_down_nofollow", testRenderEpisodesDown)
	t.Run("render_meta_and_updated_date", testRenderMetaUpdated)
	t.Run("render_stats_lang_known", testRenderStatsLang)
	t.Run("render_stats_lang_unknown", testRenderStatsLangUnknown)
	t.Run("render_fav_like_states", testRenderFavLike)
	t.Run("render_comment_mid_fallback", testRenderCommentMid)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_positive_content_raw", testRenderContentRaw)
	t.Run("render_keyword_tags_merge_dedupe_slice", testRenderKeywordTags)
	t.Run("render_intro_plain_text_and_truncation", testRenderIntro)
	t.Run("render_remarks_episode_i18n", testRenderRemarks)
	t.Run("helpers", testHelpers)
	t.Run("render_deterministic_and_no_artifacts", testRenderHygiene)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// baseConfig returns a fully-populated render input.
func baseConfig() Config {
	cfg := DefaultConfig()
	cfg.Context = Context{
		VodID:       1,
		VodName:     "测试影片",
		VodPic:      "poster.jpg",
		VodBlurb:    "这是一段简介",
		VodContent:  "正文内容",
		VodClass:    "动作,科幻",
		VodTag:      "热血,动作",
		TypeID:      1,
		TypeName:    "电影",
		VodHits:     1200,
		VodHitsWeek: 500,
		VodArea:     "大陆",
		VodLang:     "国语",
		VodRemarks:  "更新至第25集",
		VodTime:     1700000000, // 2023-11-14
		ParamSID:    1,
		ParamNID:    2,
	}
	cfg.CoverURL = "/cover/1.jpg"
	cfg.TypeURL = "/type/1"
	cfg.PlayURL = "/play/1/1/2"
	cfg.LikeID = 9
	cfg.LikeCount = 88
	cfg.PlayList = []EpisodeGroup{
		{SID: 1, From: "qiyi", FromName: "奇艺", URLs: []Episode{{NID: 1, Name: "第1集"}, {NID: 2, Name: "第2集"}}},
	}
	cfg.DownList = []EpisodeGroup{
		{SID: 1, From: "qiyi", FromName: "奇艺", URLs: []Episode{{NID: 1, Name: "第1集", URL: "/dl/1"}, {NID: 2, Name: "第2集", URL: "/dl/2"}}},
	}
	cfg.Resolvers = &Resolvers{
		PlayURLFor: func(sid, nid int) string { return fmt.Sprintf("/play/1/%d/%d", sid, nid) },
		LangKnown:  func(label, lang string) bool { return true },
		Ads:        func(slot string) string { return fmt.Sprintf("<div data-ad-slot=\"%s\"></div>", slot) },
		Comment: func(mid, rid int, csrf string) string {
			return fmt.Sprintf("<div data-comment mid=\"%d\" rid=\"%d\"></div>", mid, rid)
		},
	}
	return cfg
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 3 {
		t.Fatalf("Schema() = %d entries, want 3", len(s))
	}
	checks := []struct {
		name, typ, trait string
		def              any
		values           []string
	}{
		{"show_intro", "boolean", "show_intro", true, nil},
		{"card", "enum", "card", CardPosterH, CardValues},
		{"ratio", "string", "cover_ratio", DefaultRatio, nil},
	}
	for _, c := range checks {
		e, ok := s[c.name]
		if !ok {
			t.Fatalf("Schema() missing prop %q", c.name)
		}
		if e.Type != c.typ {
			t.Errorf("props.%s.type = %q, want %q", c.name, e.Type, c.typ)
		}
		if e.Trait != c.trait {
			t.Errorf("props.%s.trait = %q, want %q", c.name, e.Trait, c.trait)
		}
		if e.Default != c.def {
			t.Errorf("props.%s.default = %v, want %v", c.name, e.Default, c.def)
		}
		if len(e.Values) != len(c.values) {
			t.Errorf("props.%s.values = %v, want %v", c.name, e.Values, c.values)
		}
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "vod_detail" {
		t.Fatalf("ID = %q, want vod_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_vod_detail" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want detail/detail/false", m.Category, m.Kind, m.Palette)
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if len(m.PeerStyles) != 1 || m.PeerStyles[0] != "shared/css/comment.css" {
		t.Fatalf("peer_styles = %v, want [shared/css/comment.css]", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v", m.Assets)
	}
	if len(m.Props) != 3 {
		t.Fatalf("meta props = %d, want 3", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "detail" {
		t.Fatalf("pageTypes = %v, want [detail]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 1 || m.Context.Requires[0] != "obj.vod_id" {
		t.Fatalf("requires = %v, want [obj.vod_id]", m.Context.Requires)
	}
	if m.Data.Source != "page_obj" || m.Data.ObjectKey != "obj" {
		t.Fatalf("data = %+v, want {page_obj obj}", m.Data)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if !p.ShowIntro || p.Card != CardPosterH || p.Ratio != DefaultRatio {
		t.Fatalf("DefaultProps() = %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	for _, c := range CardValues {
		if err := (Props{ShowIntro: true, Card: c, Ratio: DefaultRatio}).Validate(); err != nil {
			t.Errorf("Props{card:%q}.Validate() = %v, want nil", c, err)
		}
	}
	for _, c := range []string{"", "landscape", "portrait", "poster-x"} {
		if err := (Props{ShowIntro: true, Card: c, Ratio: DefaultRatio}).Validate(); err == nil {
			t.Errorf("Props{card:%q}.Validate() = nil, want error", c)
		}
	}
}

func testNormalize(t *testing.T) {
	cases := []struct {
		in, want Props
	}{
		{Props{ShowIntro: false, Card: "", Ratio: ""}, Props{ShowIntro: false, Card: CardPosterH, Ratio: DefaultRatio}},
		{Props{ShowIntro: true, Card: CardPosterV, Ratio: "16-9"}, Props{ShowIntro: true, Card: CardPosterV, Ratio: "16-9"}},
		{Props{ShowIntro: true, Card: "bogus", Ratio: ""}, Props{ShowIntro: true, Card: CardPosterH, Ratio: DefaultRatio}},
	}
	for i, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("case %d: Normalize(%+v) = %+v, want %+v", i, c.in, got, c.want)
		}
	}
}

func testRenderFull(t *testing.T) {
	out := render(t, baseConfig())
	for _, want := range []string{
		`<div class="pb-vod-detail cinema-stage pb-cover pb-cover--poster-h pb-cover--landscape" data-component="vod_detail" data-cover-auto="shape">`,
		// breadcrumb
		`<a href="/" data-lang="string_home">首页</a>`,
		`<a href="/type/1">电影</a>`,
		`<span class="media-hero__crumb-cur">测试影片</span>`,
		// poster
		`<a class="media-hero__poster is-playable" href="/play/1/1/2" data-lang-aria-label="string_play">`,
		`<img data-cover src="/cover/1.jpg" alt="测试影片" width="320" height="180" decoding="async" fetchpriority="high">`,
		`<span class="media-hero__poster-play" aria-hidden="true"></span>`,
		`data-cover-auto`,
		// title + tags
		`<h1 class="media-hero__title">测试影片</h1>`,
		`<a class="media-hero__tag media-hero__tag--type" href="/type/1">电影</a>`,
		// stats
		`<ul class="media-hero__stats">`,
		`media-hero__stat--hits`,
		`media-hero__stat--week`,
		`<span class="media-hero__stat-label" data-lang="string_stat_plays">播放</span>`,
		`<span class="media-hero__stat-label" data-lang="string_stat_week_rank">周榜</span>`,
		// meta
		`<p class="media-hero__meta">`,
		`<span><span data-lang="string_updated_prefix">更新</span> 2023-11-14</span>`,
		`<span>大陆</span>`,
		`<span>国语</span>`,
		`<span data-lang="vod_remarks_ep_upto_nth" data-lang-arg="25">更新至第25集</span>`,
		// intro desc
		`<p class="media-hero__desc">这是一段简介</p>`,
		// actions
		`<a class="media-hero__play" href="/play/1/1/2">`,
		`<img class="ts-icon ts-icon--img ts-icon--play media-hero__play-ico" src="/page-builder-components/vod_detail/icons/play.svg" alt="" aria-hidden="true" decoding="async">`,
		`<span data-lang="string_play">立即播放</span>`,
		// ads
		`<div data-ad-slot="all"></div>`,
		`<div data-ad-slot="banner1"></div>`,
		`<div data-ad-slot="vod_w"></div>`,
		// intro section
		`<section class="media-panel media-panel--cinema pb-vod-detail__intro" id="media-intro">`,
		`<h2 class="media-panel__title" data-lang="string_vod_synopsis">剧情简介</h2>`,
		`<div class="media-panel__body">正文内容</div>`,
		// eps section
		`<section class="media-panel media-panel--cinema pb-vod-detail__eps" id="media-eps">`,
		`<h2 class="media-panel__title" data-lang="string_vod_bfdz">选集</h2>`,
		`<div class="eps eps--media" data-group-count="1">`,
		// down section
		`<section class="media-panel media-panel--cinema pb-vod-detail__down">`,
		`<h2 class="media-panel__title" data-lang="string_vod_xzdz">下载</h2>`,
		// comment section
		`<section class="media-panel media-panel--cinema pb-vod-detail__cmt" id="media-cmt">`,
		`<div data-comment mid="1" rid="1"></div>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("full output missing %q:\n%s", want, out)
		}
	}
}

func testRenderZeroVodID(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.VodID = 0
	if got := render(t, cfg); got != "" {
		t.Fatalf("vod_id=0 must render nothing, got:\n%s", got)
	}
}

func testRenderMinimal(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context = Context{VodID: 5, VodName: "无名影片", VodPic: "p.jpg"}
	out := render(t, cfg)

	for _, want := range []string{
		`data-component="vod_detail"`,
		`<span class="media-hero__crumb-cur">无名影片</span>`,
		`<h1 class="media-hero__title">无名影片</h1>`,
		`<section class="media-panel media-panel--cinema pb-vod-detail__cmt" id="media-cmt">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("minimal output missing %q:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{
		"media-hero__stats", "media-hero__meta", "media-hero__desc",
		"pb-vod-detail__intro", "pb-vod-detail__eps", "pb-vod-detail__down",
		"is-playable", "media-hero__tag--type", "media-hero__tag--keyword",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("minimal output must not contain %q:\n%s", forbidden, out)
		}
	}
}

func testRenderShowIntroFalse(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.ShowIntro = false
	out := render(t, cfg)

	if strings.Contains(out, "pb-vod-detail__intro") || strings.Contains(out, "剧情简介") {
		t.Errorf("show_intro=false must hide the intro panel:\n%s", out)
	}
	// Everything else still renders.
	if !strings.Contains(out, `data-component="vod_detail"`) || !strings.Contains(out, `id="media-eps"`) {
		t.Errorf("show_intro=false should not drop the rest:\n%s", out)
	}
}

func testRenderCoverOverride(t *testing.T) {
	cfg := baseConfig()
	cfg.Resolvers.TypeCover = func(typeID int) *TypeCover {
		return &TypeCover{Ratio: "9-16", W: 9, H: 16, Orient: OrientVertical}
	}
	out := render(t, cfg)
	// type cover overrides card -> poster-v and ratio -> 9-16 (portrait).
	if !strings.Contains(out, `pb-cover pb-cover--poster-v pb-cover--ratio-9-16`) {
		t.Errorf("type-cover override missing poster-v/9-16 classes:\n%s", out)
	}
	if strings.Contains(out, "pb-cover--landscape") {
		t.Errorf("9-16 must not be landscape:\n%s", out)
	}
}

func testRenderEpisodesPlay(t *testing.T) {
	cfg := baseConfig()
	cfg.DownList = nil // isolate the play list so the nofollow assertion is scoped
	out := render(t, cfg)
	// single group: no group title, active group (sid=1) and active ep (nid=2).
	for _, want := range []string{
		`<div class="eps eps--media" data-group-count="1">`,
		`<div class="eps-g is-cur" data-sid="1">`,
		`<li class=""><a href="/play/1/1/1" data-nid="1">第1集</a></li>`,
		`<li class=" is-cur"><a href="/play/1/1/2" data-nid="2">第2集</a></li>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("eps play output missing %q:\n%s", want, out)
		}
	}
	// play episodes must not carry rel=nofollow (down does; see the down test).
	if strings.Contains(out, "rel=\"nofollow\"") {
		t.Errorf("play episodes must not use rel=nofollow:\n%s", out)
	}
}

func testRenderEpisodesMultiGroup(t *testing.T) {
	cfg := baseConfig()
	cfg.PlayList = []EpisodeGroup{
		{SID: 1, From: "qiyi", FromName: "奇艺", Note: "高清", URLs: []Episode{{NID: 1, Name: "第1集"}}},
		{SID: 2, From: "qq", FromName: "", URLs: []Episode{{NID: 1, Name: "第1集"}}},
	}
	cfg.DownList = nil
	out := render(t, cfg)
	for _, want := range []string{
		`<div class="eps eps--media" data-group-count="2">`,
		`<div class="eps-g is-cur" data-sid="1">`,
		`<div class="">奇艺 <em>高清</em></div>`,
		`<div class="eps-g" data-sid="2">`,
		`<div class="">qq</div>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("multi-group output missing %q:\n%s", want, out)
		}
	}
}

func testRenderEpisodesDown(t *testing.T) {
	out := render(t, baseConfig())
	for _, want := range []string{
		`<a href="/dl/1" rel="nofollow" data-nid="1">第1集</a>`,
		`<a href="/dl/2" rel="nofollow" data-nid="2">第2集</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("down output missing %q:\n%s", want, out)
		}
	}
}

func testRenderMetaUpdated(t *testing.T) {
	// vod_time_add fallback when vod_time is zero.
	cfg := baseConfig()
	cfg.Context.VodTime = 0
	cfg.Context.VodTimeAdd = 1672531200 // 2023-01-01
	out := render(t, cfg)
	if !strings.Contains(out, `更新</span> 2023-01-01</span>`) {
		t.Errorf("vod_time_add fallback date missing:\n%s", out)
	}

	// no meta at all -> no meta row.
	cfg2 := baseConfig()
	cfg2.Context.VodArea = ""
	cfg2.Context.VodLang = ""
	cfg2.Context.VodRemarks = ""
	cfg2.Context.VodTime = 0
	cfg2.Context.VodTimeAdd = 0
	out2 := render(t, cfg2)
	if strings.Contains(out2, `class="media-hero__meta"`) {
		t.Errorf("no meta values must not render the meta row:\n%s", out2)
	}
}

func testRenderStatsLang(t *testing.T) {
	out := render(t, baseConfig())
	if !strings.Contains(out, `<em>1200</em>`) || !strings.Contains(out, `<em>500</em>`) {
		t.Errorf("stat values missing:\n%s", out)
	}
	if !strings.Contains(out, `data-lang="string_stat_plays"`) || !strings.Contains(out, `data-lang="string_stat_week_rank"`) {
		t.Errorf("known stat lang keys must emit data-lang:\n%s", out)
	}
}

func testRenderStatsLangUnknown(t *testing.T) {
	cfg := baseConfig()
	cfg.Resolvers.LangKnown = func(label, lang string) bool { return false }
	out := render(t, cfg)
	if strings.Contains(out, `data-lang="string_stat_plays"`) {
		t.Errorf("unknown stat lang key must not emit data-lang:\n%s", out)
	}
	if !strings.Contains(out, `>播放</span>`) {
		t.Errorf("stat label must still render without data-lang:\n%s", out)
	}
}

func testRenderFavLike(t *testing.T) {
	// not favourited, liked.
	out := render(t, baseConfig())
	for _, want := range []string{
		`<div class="media-hero__follow mac_ulog" data-type="2" data-mid="1" data-id="1" data-uid="" role="button" tabindex="0">`,
		`<span data-lang="string_fav">收藏</span>`,
		`<div class="media-hero__follow media-hero__like mac_ulog is_fav" data-type="6" data-mid="1" data-id="1" data-uid="9"`,
		`<span data-lang="string_detail_up_done">已赞</span>`,
		`<em class="mac_ulog_count">88</em>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("fav/like output missing %q:\n%s", want, out)
		}
	}

	// favourited.
	cfg := baseConfig()
	cfg.FavID = 7
	cfg.LikeID = 0
	out = render(t, cfg)
	if !strings.Contains(out, `mac_ulog is_fav" data-type="2" data-mid="1" data-id="1" data-uid="7"`) {
		t.Errorf("favourited state missing is_fav/uid:\n%s", out)
	}
	if !strings.Contains(out, `<span data-lang="string_isfav">已收藏</span>`) {
		t.Errorf("favourited label missing:\n%s", out)
	}
	if !strings.Contains(out, `<span data-lang="string_stat_likes">点赞</span>`) {
		t.Errorf("not-liked label missing:\n%s", out)
	}
}

func testRenderCommentMid(t *testing.T) {
	// comment_mid unset -> maccms.mid (2) wins over the final 1 fallback.
	cfg := baseConfig()
	cfg.CommentMid = 0
	cfg.Context.Mid = 2
	out := render(t, cfg)
	if !strings.Contains(out, `<div data-comment mid="2" rid="1"></div>`) {
		t.Errorf("maccms.mid fallback missing (want mid=2):\n%s", out)
	}

	// explicit comment_mid wins.
	cfg.CommentMid = 7
	out = render(t, cfg)
	if !strings.Contains(out, `<div data-comment mid="7" rid="1"></div>`) {
		t.Errorf("explicit comment_mid missing (want mid=7):\n%s", out)
	}

	// both unset -> 1.
	cfg.CommentMid = 0
	cfg.Context.Mid = 0
	out = render(t, cfg)
	if !strings.Contains(out, `<div data-comment mid="1" rid="1"></div>`) {
		t.Errorf("final fallback missing (want mid=1):\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.VodName = `<script>alert(1)</script>`
	cfg.Context.TypeName = `<img src=x onerror=alert(1)>`
	cfg.Context.VodClass = `<b>注入</b>`
	cfg.Context.VodTag = ""
	cfg.Context.VodArea = `<i>area</i>`
	cfg.Context.VodLang = `"><svg onload=alert(1)>`
	cfg.Context.VodRemarks = `</span><script>alert(1)</script>`
	cfg.Context.VodContent = "" // drop the raw intro so only escaped fields remain
	out := render(t, cfg)

	for _, forbidden := range []string{
		`<script>alert(1)</script>`,
		`<img src=x onerror=alert(1)>`,
		`<b>注入</b>`,
		`<i>area</i>`,
		`"><svg onload=alert(1)>`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("hostile input was not escaped: %q present in:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("expected escaped title entity in output:\n%s", out)
	}
}

func testRenderContentRaw(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.VodContent = `<p>富文本 <b>加粗</b></p>`
	out := render(t, cfg)
	// v11 `{{ obj.vod_content|raw }}`: content is emitted verbatim.
	if !strings.Contains(out, `<div class="media-panel__body"><p>富文本 <b>加粗</b></p></div>`) {
		t.Errorf("vod_content should be emitted raw:\n%s", out)
	}
}

func testRenderKeywordTags(t *testing.T) {
	out := render(t, baseConfig())
	// Class=动作,科幻 Tag=热血,动作 -> 动作,科幻,热血 (动作 deduped), and 电影 (type) excluded.
	for _, want := range []string{"动作", "科幻", "热血"} {
		if !strings.Contains(out, `<span class="media-hero__tag media-hero__tag--keyword">`+want+`</span>`) {
			t.Errorf("keyword tag %q missing:\n%s", want, out)
		}
	}
	if strings.Contains(out, `<span class="media-hero__tag media-hero__tag--keyword">电影</span>`) {
		t.Errorf("keyword equal to type_name must be dropped:\n%s", out)
	}
	if got := strings.Count(out, `media-hero__tag media-hero__tag--keyword`); got != 3 {
		t.Errorf("keyword count = %d, want 3:\n%s", got, out)
	}

	// slice to first 4.
	cfg := baseConfig()
	cfg.Context.VodClass = "一,二,三,四,五"
	cfg.Context.VodTag = ""
	cfg.Context.TypeName = ""
	out = render(t, cfg)
	if strings.Contains(out, "五") {
		t.Errorf("6th tag must be sliced away:\n%s", out)
	}
	if got := strings.Count(out, `media-hero__tag media-hero__tag--keyword`); got != 4 {
		t.Errorf("keyword count = %d, want 4:\n%s", got, out)
	}
}

func testRenderIntro(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.VodBlurb = `<!--c--><p>开头 &amp; <b>加粗</b>&nbsp;结尾</p>`
	cfg.Context.VodContent = ""
	out := render(t, cfg)
	if strings.Contains(out, "<p>") || strings.Contains(out, "<b>") || strings.Contains(out, "<!--") {
		t.Errorf("intro must strip tags/comments:\n%s", out)
	}
	if !strings.Contains(out, "开头 &amp; 加粗 结尾") {
		t.Errorf("intro plain-text result missing:\n%s", out)
	}

	// truncation to 200 chars + ellipsis.
	long := strings.Repeat("字", 250)
	cfg.Context.VodBlurb = long
	out = render(t, cfg)
	if !strings.Contains(out, "…") {
		t.Errorf("long intro must carry the ellipsis:\n%s", out)
	}
	if got := strings.Count(out, "字"); got != 200 {
		t.Errorf("truncated intro rune count = %d, want 200:\n%s", got, out)
	}

	// content fallback when blurb empty.
	cfg.Context.VodBlurb = ""
	cfg.Context.VodContent = "正文作为简介"
	out = render(t, cfg)
	if !strings.Contains(out, `<p class="media-hero__desc">正文作为简介</p>`) {
		t.Errorf("content fallback intro missing:\n%s", out)
	}
}

func testRenderRemarks(t *testing.T) {
	cases := []struct {
		remarks string
		key     string
		arg     string
	}{
		{"更新至第25集", "vod_remarks_ep_upto_nth", "25"},
		{"全25集", "vod_remarks_ep_all", "25"},
		{"共12集", "vod_remarks_ep_total", "12"},
		{"连载至8集", "vod_remarks_ep_serial", "8"},
	}
	for _, c := range cases {
		cfg := baseConfig()
		cfg.Context.VodRemarks = c.remarks
		out := render(t, cfg)
		want := `<span data-lang="` + c.key + `" data-lang-arg="` + c.arg + `">` + c.remarks + `</span>`
		if !strings.Contains(out, want) {
			t.Errorf("remarks %q: missing %q:\n%s", c.remarks, want, out)
		}
	}

	cfg := baseConfig()
	cfg.Context.VodRemarks = " 蓝光无删减 "
	out := render(t, cfg)
	if !strings.Contains(out, `<span>蓝光无删减</span>`) {
		t.Errorf("raw remarks missing:\n%s", out)
	}
	if strings.Contains(out, "vod_remarks_ep_") {
		t.Errorf("raw remarks must not carry a vod_remarks_ep_ key:\n%s", out)
	}
}

func testHelpers(t *testing.T) {
	// PlainText
	cases := []struct{ in, want string }{
		{"", ""},
		{"<p>你好</p>", "你好"},
		{"<!--x-->正文", "正文"},
		{"&amp;", "&"},
		{"a\u00A0b\u3000c", "a b c"},
		{"  多   空白  ", "多 空白"},
	}
	for _, c := range cases {
		if got := PlainText(c.in); got != c.want {
			t.Errorf("PlainText(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	// MergeTags
	mt := []struct{ txt, str, want string }{
		{"动作,科幻", "热血,动作", "动作,科幻,热血"},
		{"动作,科幻", "", "动作,科幻"},
		{"", "热血,动作", "热血,动作"},
		{"", "", ""},
		{"a,,b", "b,c", "a,b,c"},
	}
	for _, c := range mt {
		if got := MergeTags(c.txt, c.str); got != c.want {
			t.Errorf("MergeTags(%q,%q) = %q, want %q", c.txt, c.str, got, c.want)
		}
	}

	// cover classes/style
	if got := coverClasses(coverProps{Card: CardPosterH, Ratio: DefaultRatio}); got != "pb-cover pb-cover--poster-h pb-cover--landscape" {
		t.Errorf("default coverClasses = %q", got)
	}
	if got := coverClasses(coverProps{Card: CardPosterV, Ratio: "9-16"}); got != "pb-cover pb-cover--poster-v pb-cover--ratio-9-16" {
		t.Errorf("9-16 coverClasses = %q", got)
	}
	if got := coverStyle(coverProps{Card: CardPosterH, Ratio: "21-9"}); got != "--pb-cover-ratio: 21 / 9" {
		t.Errorf("custom ratio coverStyle = %q", got)
	}
	if got := coverStyle(coverProps{Card: CardPosterH, Ratio: "16-9"}); got != "" {
		t.Errorf("known ratio coverStyle = %q, want empty", got)
	}
}

func testRenderHygiene(t *testing.T) {
	cfg := baseConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_txt_merge(", "mac_type_cover(", "obj.vod_", "plain_text"} {
		if strings.Contains(first, forbidden) {
			t.Errorf("render must not contain %q", forbidden)
		}
	}
	// The cover-shape script is static JS reproduced from the v11 template.
	if !strings.Contains(first, "mac_cover_shape") || !strings.Contains(first, "data-cover-auto") {
		t.Errorf("cover-shape script missing:\n%s", first)
	}
}
