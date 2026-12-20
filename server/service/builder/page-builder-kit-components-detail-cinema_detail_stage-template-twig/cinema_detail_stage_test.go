package cinemadetailstage

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// fullConfig returns a representative, fully-populated render input.
func fullConfig() Config {
	return Config{
		Obj: Detail{
			VODID:    1,
			Name:     "测试影片",
			Blurb:    "这是一部很好的影片",
			Content:  "这是正文",
			Class:    "动作,科幻",
			Tag:      "热血,动作",
			TypeName: "电影",
			Year:     2024,
			Area:     "大陆",
			Lang:     "国语",
			Remarks:  "更新至第25集",
			Score:    "9.5",
		},
		CoverURL: "/cover/1.jpg",
		TypeURL:  "/type/1",
		PlayURL:  "/play/1/1/1",
		HomeURL:  "/",
	}
}

// ---- component identity / schema ------------------------------------------

func TestComponentMetadata(t *testing.T) {
	c := Component()
	if c.ID != "cinema_detail_stage" {
		t.Fatalf("ID = %q, want cinema_detail_stage", c.ID)
	}
	if c.LabelKey != "admin/themedesign/pb_block_cinema_detail_stage" {
		t.Fatalf("LabelKey = %q", c.LabelKey)
	}
	if c.Category != "detail" || c.Kind != "detail" {
		t.Fatalf("Category/Kind = %q/%q, want detail/detail", c.Category, c.Kind)
	}
	if c.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if c.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", c.StyleMode)
	}
	if len(c.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", c.PeerStyles)
	}
	if c.Assets["css"] != "style.css" || c.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", c.Assets)
	}
	if len(c.Context.PageTypes) != 1 || c.Context.PageTypes[0] != "detail" {
		t.Fatalf("PageTypes = %v, want [detail]", c.Context.PageTypes)
	}
	if len(c.Context.Requires) != 1 || c.Context.Requires[0] != "obj.vod_id" {
		t.Fatalf("Requires = %v, want [obj.vod_id]", c.Context.Requires)
	}
	if len(c.Props) != 0 {
		t.Fatalf("Props = %v, want empty (component.json \"props\": {})", c.Props)
	}
}

func TestSchemaEmpty(t *testing.T) {
	s := Schema()
	if s == nil {
		t.Fatalf("Schema() returned nil, want empty non-nil map")
	}
	if len(s) != 0 {
		t.Fatalf("schema prop count = %d, want 0", len(s))
	}
}

// ---- obj.vod_id guard ------------------------------------------------------

func TestRenderNoVODIDRendersNothing(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.VODID = 0
	if got := render(t, cfg); got != "" {
		t.Fatalf("vod_id=0 must render nothing, got:\n%s", got)
	}
}

func TestRenderVODIDPresentRenders(t *testing.T) {
	out := render(t, fullConfig())
	if !strings.Contains(out, `data-component="cinema_detail_stage"`) {
		t.Fatalf("render missing component marker:\n%s", out)
	}
}

// ---- full structure --------------------------------------------------------

func TestRenderFullStructure(t *testing.T) {
	out := render(t, fullConfig())
	for _, want := range []string{
		`<div class="pb-cinema-stage cinema-stage" data-component="cinema_detail_stage">`,
		`<header class="media-hero">`,
		`<nav class="media-hero__crumb" aria-label="breadcrumb">`,
		`data-lang="string_home"`,
		`<span class="media-hero__crumb-cur">测试影片</span>`,
		`<img data-cover src="/cover/1.jpg" alt="测试影片" decoding="async" fetchpriority="high">`,
		`<h1 class="media-hero__title">测试影片</h1>`,
		`<a class="media-hero__tag media-hero__tag--type" href="/type/1">电影</a>`,
		`<p class="media-hero__meta">`,
		`<p class="media-hero__desc">这是一部很好的影片</p>`,
		`<a class="media-hero__play" href="/play/1/1/1" data-lang="string_play">立即播放</a>`,
		`<div class="media-hero__rating" data-lang-title="string_vod_rating_label" title="评分">`,
		`<strong>9.5</strong>`,
		`<nav class="media-tabs media-tabs--cinema" data-lang-aria-label="cinema_detail_section_aria" aria-label="详情分区">`,
		`<a class="is-on" href="#media-eps" data-lang="string_vod_bfdz">选集</a>`,
		`<a href="#media-intro" data-lang="string_play_jj">简介</a>`,
		`<a href="#media-cmt" data-lang="manga_comment">评论</a>`,
		`<a href="#media-related" data-lang="string_vod_recommend">推荐</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("full render missing %q:\n%s", want, out)
		}
	}
}

// ---- play toggles ----------------------------------------------------------

func TestRenderNoPlayUsesLiteralJS(t *testing.T) {
	cfg := fullConfig()
	cfg.PlayURL = ""
	out := render(t, cfg)

	if strings.Contains(out, "is-playable") {
		t.Fatalf("no-play render must not carry is-playable")
	}
	if strings.Contains(out, `class="media-hero__poster-play"`) {
		t.Fatalf("no-play render must not render the poster-play span")
	}
	if strings.Contains(out, `class="media-hero__play"`) {
		t.Fatalf("no-play render must not render the play action")
	}
	// the no-play poster keeps the v11 literal href="javascript:;" and tabindex.
	if !strings.Contains(out, `href="javascript:;" tabindex="-1"`) {
		t.Fatalf("no-play poster must use href=\"javascript:;\" tabindex=\"-1\":\n%s", out)
	}
}

func TestRenderWithPlay(t *testing.T) {
	out := render(t, fullConfig())
	if !strings.Contains(out, `class="media-hero__poster is-playable"`) {
		t.Fatalf("play render missing is-playable:\n%s", out)
	}
	if !strings.Contains(out, `href="/play/1/1/1" data-lang-aria-label="string_play_ljbf" aria-label="立即播放"`) {
		t.Fatalf("play poster missing play href/aria:\n%s", out)
	}
	if !strings.Contains(out, `class="media-hero__poster-play"`) {
		t.Fatalf("play render missing poster-play span")
	}
}

// ---- intro ----------------------------------------------------------------

func TestRenderIntroFallbackToContent(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Blurb = ""
	cfg.Obj.Content = "正文作为简介"
	out := render(t, cfg)
	if !strings.Contains(out, `<p class="media-hero__desc">正文作为简介</p>`) {
		t.Fatalf("content fallback intro missing:\n%s", out)
	}
}

func TestRenderIntroPlainTextStripsHTMLAndEntities(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Blurb = `<!-- c --><p>开头 &amp; <b>加粗</b>&nbsp;结尾</p>`
	out := render(t, cfg)
	// raw tags must be stripped by plain_text.
	if strings.Contains(out, "<p>") || strings.Contains(out, "<b>") || strings.Contains(out, "<!--") {
		t.Fatalf("intro must strip tags/comments:\n%s", out)
	}
	// the decoded & is re-escaped by html/template in text context: the plain
	// text is "开头 & 加粗 结尾" and the &amp; entity / &nbsp; are decoded away.
	if !strings.Contains(out, "开头 &amp; 加粗 结尾") {
		t.Fatalf("intro plain-text result missing:\n%s", out)
	}
}

func TestRenderIntroTruncation(t *testing.T) {
	cfg := fullConfig()
	long := strings.Repeat("字", 250)
	cfg.Obj.Blurb = long
	out := render(t, cfg)
	if strings.Contains(out, "…") == false {
		t.Fatalf("long intro must carry the ellipsis:\n%s", out)
	}
	// the intro must be truncated to 200 characters + ellipsis.
	if got := strings.Count(out, "字"); got != 200 {
		t.Fatalf("truncated intro rune count = %d, want 200:\n%s", got, out)
	}

	cfg.Obj.Blurb = strings.Repeat("字", 200)
	out = render(t, cfg)
	if strings.Contains(out, "…") {
		t.Fatalf("200-char intro must not carry the ellipsis")
	}
}

// ---- keyword tags ----------------------------------------------------------

func TestRenderKeywordTagsMergeDedupeSlice(t *testing.T) {
	out := render(t, fullConfig())
	// Class=动作,科幻 Tag=热血,动作 → merged 动作,科幻,热血 (动作 deduped).
	for _, want := range []string{"动作", "科幻", "热血"} {
		if !strings.Contains(out, `<span class="media-hero__tag media-hero__tag--keyword">`+want+`</span>`) {
			t.Fatalf("keyword tag %q missing:\n%s", want, out)
		}
	}
	// the keyword span must appear exactly 3 times (one per merged tag).
	if got := strings.Count(out, `media-hero__tag media-hero__tag--keyword`); got != 3 {
		t.Fatalf("keyword tag count = %d, want 3", got)
	}
}

func TestRenderKeywordTagsDropTypeNameAndEmpty(t *testing.T) {
	cfg := fullConfig()
	// class includes the type name and a blank entry; only distinct non-type
	// keywords survive.
	cfg.Obj.Class = "电影,,科幻"
	cfg.Obj.Tag = ""
	cfg.Obj.TypeName = "电影"
	out := render(t, cfg)
	if strings.Contains(out, `<span class="media-hero__tag media-hero__tag--keyword">电影</span>`) {
		t.Fatalf("keyword equal to type_name must be dropped:\n%s", out)
	}
	if !strings.Contains(out, `<span class="media-hero__tag media-hero__tag--keyword">科幻</span>`) {
		t.Fatalf("distinct keyword must survive:\n%s", out)
	}
	if got := strings.Count(out, `media-hero__tag media-hero__tag--keyword`); got != 1 {
		t.Fatalf("keyword count = %d, want 1", got)
	}
}

func TestRenderKeywordTagsSliceToFour(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Class = "一,二,三,四,五"
	cfg.Obj.Tag = ""
	cfg.Obj.TypeName = ""
	out := render(t, cfg)
	if strings.Contains(out, "五") {
		t.Fatalf("sixth tag must be sliced away (first 4 only):\n%s", out)
	}
	if got := strings.Count(out, `media-hero__tag media-hero__tag--keyword`); got != 4 {
		t.Fatalf("keyword count = %d, want 4", got)
	}
}

// ---- hero meta -------------------------------------------------------------

func TestRenderMetaOrderAndValues(t *testing.T) {
	out := render(t, fullConfig())
	meta := out
	// year, area, lang, then the remarks span, in that order.
	iYear := strings.Index(meta, `<span>2024</span>`)
	iArea := strings.Index(meta, `<span>大陆</span>`)
	iLang := strings.Index(meta, `<span>国语</span>`)
	iRemarks := strings.Index(meta, `data-lang="vod_remarks_ep_upto_nth"`)
	if iYear < 0 || iArea < 0 || iLang < 0 || iRemarks < 0 {
		t.Fatalf("meta spans missing:\n%s", out)
	}
	if !(iYear < iArea && iArea < iLang && iLang < iRemarks) {
		t.Fatalf("meta order wrong (year<area<lang<remarks):\n%s", out)
	}
}

func TestRenderMetaOmitsZeroYear(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Year = 0
	cfg.Obj.Area = ""
	cfg.Obj.Lang = ""
	cfg.Obj.Remarks = ""
	out := render(t, cfg)
	if strings.Contains(out, `<p class="media-hero__meta">`) {
		t.Fatalf("no meta values must not render the meta row:\n%s", out)
	}
}

// ---- episode remarks -------------------------------------------------------

func TestRenderRemarksEpisodeI18n(t *testing.T) {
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
		cfg := fullConfig()
		cfg.Obj.Remarks = c.remarks
		out := render(t, cfg)
		want := `<span data-lang="` + c.key + `" data-lang-arg="` + c.arg + `">` + c.remarks + `</span>`
		if !strings.Contains(out, want) {
			t.Fatalf("remarks %q: missing %q:\n%s", c.remarks, want, out)
		}
	}
}

func TestRenderRemarksRaw(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Remarks = " 蓝光无删减 "
	out := render(t, cfg)
	// trimmed raw text renders verbatim without the i18n span.
	if !strings.Contains(out, `<span>蓝光无删减</span>`) {
		t.Fatalf("raw remarks missing:\n%s", out)
	}
	if strings.Contains(out, `vod_remarks_ep_`) {
		t.Fatalf("raw remarks must not carry a vod_remarks_ep_ key:\n%s", out)
	}
}

// ---- score ----------------------------------------------------------------

func TestRenderScoreGuard(t *testing.T) {
	for _, hide := range []string{"", "0", "0.0"} {
		cfg := fullConfig()
		cfg.Obj.Score = hide
		out := render(t, cfg)
		if strings.Contains(out, `class="media-hero__rating"`) {
			t.Fatalf("score %q must hide the rating badge:\n%s", hide, out)
		}
	}
	cfg := fullConfig()
	cfg.Obj.Score = "8.7"
	out := render(t, cfg)
	if !strings.Contains(out, `<strong>8.7</strong>`) {
		t.Fatalf("score 8.7 must render:\n%s", out)
	}
}

// ---- intro tab -------------------------------------------------------------

func TestRenderShowIntroTabOnlyWhenContent(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Content = ""
	out := render(t, cfg)
	if strings.Contains(out, `href="#media-intro"`) {
		t.Fatalf("empty content must drop the 简介 tab:\n%s", out)
	}
	if !strings.Contains(out, `<a class="is-on" href="#media-eps"`) {
		t.Fatalf("选集 tab must always render")
	}

	cfg.Obj.Content = "有正文"
	out = render(t, cfg)
	if !strings.Contains(out, `<a href="#media-intro" data-lang="string_play_jj">简介</a>`) {
		t.Fatalf("non-empty content must render the 简介 tab:\n%s", out)
	}
}

// ---- escaping --------------------------------------------------------------

func TestRenderEscapesTitle(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.Name = `<script>alert(1)</script>`
	out := render(t, cfg)
	if strings.Contains(out, "<script>") {
		t.Fatalf("title must be escaped:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("title must be HTML-escaped:\n%s", out)
	}
}

func TestRenderEscapesTypeAndKeywordTags(t *testing.T) {
	cfg := fullConfig()
	cfg.Obj.TypeName = `<img src=x onerror=alert(1)>`
	cfg.Obj.Class = `<b>注入</b>`
	cfg.Obj.Tag = ""
	out := render(t, cfg)
	if strings.Contains(out, "<img src=x") || strings.Contains(out, "<b>") {
		t.Fatalf("type/keyword tags must be escaped:\n%s", out)
	}
}

func TestRenderNeutralizesUnsafePlayURL(t *testing.T) {
	cfg := fullConfig()
	cfg.PlayURL = "javascript:alert(1)"
	out := render(t, cfg)
	if strings.Contains(out, `href="javascript:alert(1)"`) {
		t.Fatalf("javascript: play URL must be neutralized:\n%s", out)
	}
}

func TestRenderNeutralizesUnsafeTypeURL(t *testing.T) {
	cfg := fullConfig()
	cfg.TypeURL = "javascript:alert(1)"
	out := render(t, cfg)
	if strings.Contains(out, `href="javascript:alert(1)"`) {
		t.Fatalf("javascript: type URL must be neutralized:\n%s", out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := fullConfig()
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, fullConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_txt_merge(", "plain_text", "obj.vod_"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}

// ---- helpers ---------------------------------------------------------------

func TestPlainText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"<p>你好</p>", "你好"},
		{"<!--x-->正文", "正文"},
		{"&amp;", "&"},
		{"&amp;lt;", "<"}, // two-pass entity decode
		{"a\u00A0b\u3000c", "a b c"},
		{"  多   空白  ", "多 空白"},
		{"<速度与激情>", "<速度与激情>"}, // 书名号 not treated as a tag
	}
	for _, c := range cases {
		if got := PlainText(c.in); got != c.want {
			t.Fatalf("PlainText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMergeTags(t *testing.T) {
	cases := []struct{ txt, str, want string }{
		{"动作,科幻", "热血,动作", "动作,科幻,热血"},
		{"动作,科幻", "", "动作,科幻"}, // str empty → verbatim
		{"", "热血,动作", "热血,动作"},
		{"", "", ""},
		{"a,,b", "b,c", "a,b,c"},
	}
	for _, c := range cases {
		if got := MergeTags(c.txt, c.str); got != c.want {
			t.Fatalf("MergeTags(%q,%q) = %q, want %q", c.txt, c.str, got, c.want)
		}
	}
}

func TestEpisodeRemarks(t *testing.T) {
	cases := []struct {
		in   string
		key  string
		arg  string
		text string
	}{
		{"更新至第25集", "vod_remarks_ep_upto_nth", "25", "更新至第25集"},
		{"全25集", "vod_remarks_ep_all", "25", "全25集"},
		{"共12集", "vod_remarks_ep_total", "12", "共12集"},
		{"连载至8集", "vod_remarks_ep_serial", "8", "连载至8集"},
		{" 蓝光 ", "", "", "蓝光"}, // raw
		{"", "", "", ""},
	}
	for _, c := range cases {
		got := episodeRemarks(c.in)
		if got.Text != c.text || got.LangKey != c.key || got.Arg != c.arg {
			t.Fatalf("episodeRemarks(%q) = %+v, want {text:%q key:%q arg:%q}", c.in, got, c.text, c.key, c.arg)
		}
	}
}
