package voddown

import (
	"bytes"
	"encoding/json"
	"reflect"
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

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "vod_down" {
		t.Fatalf("ID = %q, want vod_down", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_vod_down" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("Category/Kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false")
	}
	if !reflect.DeepEqual(m.PeerStyles, []string{}) {
		t.Fatalf("PeerStyles = %v, want []", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if !reflect.DeepEqual(m.Context.PageTypes, []string{"detail", "play"}) {
		t.Fatalf("PageTypes = %v, want [detail play]", m.Context.PageTypes)
	}
	if !reflect.DeepEqual(m.Context.Requires, []string{"vod"}) {
		t.Fatalf("Requires = %v, want [vod]", m.Context.Requires)
	}
}

func TestSchemaProps(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("schema prop count = %d, want 1", len(s))
	}
	p, ok := s["show_intro"]
	if !ok || p.Type != "boolean" || p.Default != true {
		t.Fatalf("show_intro schema = %+v, want boolean default true", p)
	}
}

func TestPropsJSONContract(t *testing.T) {
	p := Props{ShowIntro: boolPtr(true)}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{"show_intro":true}` {
		t.Errorf("props marshal mismatch: %s", b)
	}
	// unset show_intro is omitted (the runtime default chain applies true).
	if b2, _ := json.Marshal(Props{}); string(b2) != `{}` {
		t.Errorf("empty props marshal mismatch: %s", b2)
	}
}

// ---- default render --------------------------------------------------------

func TestRenderDefaultEmptyState(t *testing.T) {
	out := render(t, DefaultConfig())
	// no downs → the empty_state include; no sources; no intro (no cover).
	if !strings.Contains(out, `class="pb-empty-state" data-component="empty_state" role="status"`) {
		t.Fatalf("empty render missing empty_state: %s", out)
	}
	if !strings.Contains(out, `data-lang="vod_down_empty_title"`) {
		t.Fatalf("empty_state missing title lang key: %s", out)
	}
	if !strings.Contains(out, "暂无下载资源") {
		t.Fatalf("empty_state missing title text: %s", out)
	}
	if !strings.Contains(out, `data-lang="art_read_back_detail"`) {
		t.Fatalf("empty_state missing cta lang key: %s", out)
	}
	if !strings.Contains(out, "返回详情") {
		t.Fatalf("empty_state missing cta text: %s", out)
	}
	if !strings.Contains(out, `href="/"`) {
		t.Fatalf("empty_state cta must default to /: %s", out)
	}
	if strings.Contains(out, `class="pb-vod-down__src"`) {
		t.Fatalf("empty render must not emit sources: %s", out)
	}
	if strings.Contains(out, `class="pb-vod-down__intro"`) {
		t.Fatalf("empty render must not emit the intro (no cover): %s", out)
	}
	if !strings.Contains(out, `class="is-sr-only" hidden aria-hidden="true"`) {
		t.Fatalf("empty render must emit the hidden lazy-img placeholder: %s", out)
	}
	if !strings.Contains(out, `src="`+DefaultPlaceholder+`"`) {
		t.Fatalf("empty render missing lazy placeholder src: %s", out)
	}
}

func TestRenderOuterWrapper(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `<div class="pb-vod-down" data-component="vod_down">`) {
		t.Fatalf("missing outer wrapper: %s", out)
	}
}

// ---- source list -----------------------------------------------------------

func TestRenderSourceList(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{
		{From: "HD", URLs: []DownURL{{Name: "第1集", URL: "https://x.test/1.mp4"}}},
	}
	out := render(t, cfg)
	if !strings.Contains(out, `<div class="pb-vod-down__src">`) {
		t.Fatalf("missing source block: %s", out)
	}
	// source label present with an empty data-lang (the template always emits
	// data-lang, even when the source has its own label).
	if !strings.Contains(out, `<h2 class="pb-vod-down__head" data-lang="">HD</h2>`) {
		t.Fatalf("source head mismatch: %s", out)
	}
	if !strings.Contains(out, `title="第1集"`) {
		t.Fatalf("name title missing: %s", out)
	}
	if !strings.Contains(out, `data-lang=""`) {
		t.Fatalf("present name must carry an empty data-lang: %s", out)
	}
	if !strings.Contains(out, `>第1集</span>`) {
		t.Fatalf("name text missing: %s", out)
	}
	if !strings.Contains(out, `href="https://x.test/1.mp4" rel="nofollow" data-lang="string_down_bd"`) {
		t.Fatalf("btn href/attrs missing: %s", out)
	}
	if !strings.Contains(out, "本地下载") {
		t.Fatalf("btn text missing: %s", out)
	}
	if strings.Contains(out, `class="pb-empty-state"`) {
		t.Fatalf("non-empty render must not emit empty_state: %s", out)
	}
}

func TestRenderSourceLabelFromPlayerInfo(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{
		PlayerInfo: &PlayerInfo{Show: "蓝光", From: "raw-flag"},
		URLs:       []DownURL{{Name: "第1集", URL: "https://x.test/1.mp4"}},
	}}
	out := render(t, cfg)
	if !strings.Contains(out, `>蓝光</h2>`) {
		t.Fatalf("player_info.show must win over from: %s", out)
	}
	if strings.Contains(out, "raw-flag") {
		t.Fatalf("from must not render when player_info.show is set: %s", out)
	}
}

func TestRenderSourceLabelFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{URLs: []DownURL{{Name: "第1集", URL: "https://x.test/1.mp4"}}}}
	out := render(t, cfg)
	if !strings.Contains(out, `<h2 class="pb-vod-down__head" data-lang="string_play_xl">线路</h2>`) {
		t.Fatalf("empty source label must fall back to 线路 + string_play_xl: %s", out)
	}
}

func TestRenderNameFallbackAndURLFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{
		From: "HD",
		URLs: []DownURL{{Name: "", URL: ""}},
	}}
	out := render(t, cfg)
	if !strings.Contains(out, `data-lang="vod_down_resource_default"`) {
		t.Fatalf("empty name must carry vod_down_resource_default: %s", out)
	}
	if !strings.Contains(out, `>资源</span>`) {
		t.Fatalf("empty name must fall back to 资源: %s", out)
	}
	if !strings.Contains(out, `title=""`) {
		t.Fatalf("empty raw name must render an empty title: %s", out)
	}
	if !strings.Contains(out, `href="#" rel="nofollow"`) {
		t.Fatalf("empty url must fall back to href=#: %s", out)
	}
}

func TestRenderMultipleSourcesAndURLs(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{
		{From: "HD", URLs: []DownURL{{Name: "1", URL: "/a"}, {Name: "2", URL: "/b"}}},
		{From: "BD", URLs: []DownURL{{Name: "3", URL: "/c"}}},
	}
	out := render(t, cfg)
	if got := strings.Count(out, `<div class="pb-vod-down__src">`); got != 2 {
		t.Fatalf("source count = %d, want 2", got)
	}
	if got := strings.Count(out, `<div class="pb-vod-down__item">`); got != 3 {
		t.Fatalf("item count = %d, want 3", got)
	}
}

// ---- intro -----------------------------------------------------------

func TestRenderIntro(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Name = "测试片"
	cfg.Vod.Content = "<p>这是剧情。</p>"
	cfg.ImgURL = func(s string) string { return "https://img.test/" + s }
	out := render(t, cfg)

	if !strings.Contains(out, `class="pb-vod-down__panel pb-vod-down__intro"`) {
		t.Fatalf("intro panel missing: %s", out)
	}
	if !strings.Contains(out, `data-original="https://img.test/pic.jpg"`) {
		t.Fatalf("cover data-original missing: %s", out)
	}
	if !strings.Contains(out, `alt="测试片"`) {
		t.Fatalf("cover alt missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="string_vod_introduction"`) {
		t.Fatalf("intro title lang key missing: %s", out)
	}
	if !strings.Contains(out, "剧情介绍") {
		t.Fatalf("intro title missing: %s", out)
	}
	if !strings.Contains(out, "这是剧情。") {
		t.Fatalf("intro body missing: %s", out)
	}
	if strings.Contains(out, "<p>") {
		t.Fatalf("intro body must be plain text (tags stripped): %s", out)
	}
}

func TestRenderIntroUsesBlurbWhenContentEmpty(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Content = "<p></p>"
	cfg.Vod.Blurb = "<p>短简介。</p>"
	out := render(t, cfg)
	if !strings.Contains(out, "短简介。") {
		t.Fatalf("intro must fall back to vod_blurb: %s", out)
	}
	if strings.Contains(out, "短简介。</p>") {
		t.Fatalf("blurb must be plain-texted: %s", out)
	}
}

func TestRenderIntroTruncates(t *testing.T) {
	long := strings.Repeat("字", IntroLimit+10)
	cfg := DefaultConfig()
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Content = long
	out := render(t, cfg)
	if !strings.Contains(out, "…") {
		t.Fatalf("long intro must be truncated with ellipsis: %s", out)
	}
	// the visible body is IntroLimit runes + one ellipsis.
	if got := strings.Count(out, "字"); got != IntroLimit {
		t.Fatalf("intro body rune count = %d, want %d", got, IntroLimit)
	}
}

func TestRenderIntroNotTruncatedAtLimit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Content = strings.Repeat("字", IntroLimit)
	out := render(t, cfg)
	if strings.Contains(out, "…") {
		t.Fatalf("intro at exactly the limit must not truncate: %s", out)
	}
}

func TestRenderShowIntroFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.ShowIntro = boolPtr(false)
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Content = "剧情"
	out := render(t, cfg)
	if strings.Contains(out, `class="pb-vod-down__intro"`) {
		t.Fatalf("show_intro=false must hide the intro: %s", out)
	}
	if strings.Contains(out, "剧情介绍") {
		t.Fatalf("show_intro=false must hide the intro title: %s", out)
	}
	if !strings.Contains(out, `class="is-sr-only" hidden aria-hidden="true"`) {
		t.Fatalf("show_intro=false must render the hidden placeholder: %s", out)
	}
}

func TestRenderIntroSkippedWithoutCover(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.Content = "剧情" // no Pic
	out := render(t, cfg)
	if strings.Contains(out, `class="pb-vod-down__intro"`) {
		t.Fatalf("no cover must skip the intro: %s", out)
	}
	if !strings.Contains(out, `class="is-sr-only" hidden aria-hidden="true"`) {
		t.Fatalf("no cover must render the hidden placeholder: %s", out)
	}
}

// ---- popedom gate ----------------------------------------------------------

func TestRenderGate(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Popedom = Popedom{Code: 2}
	cfg.Vod.DownList = []DownSource{{From: "HD", URLs: []DownURL{{Name: "1", URL: "/a"}}}}
	out := render(t, cfg)
	if !strings.Contains(out, `<div class="pb-vod-down__gate" data-popedom-code="2">`) {
		t.Fatalf("gate missing: %s", out)
	}
	if !strings.Contains(out, `data-lang="vod_down_no_permission"`) {
		t.Fatalf("gate default message must carry the lang key: %s", out)
	}
	if !strings.Contains(out, "暂无下载权限") {
		t.Fatalf("gate default message missing: %s", out)
	}
	// the gate replaces the source list + intro entirely.
	if strings.Contains(out, `class="pb-vod-down__src"`) || strings.Contains(out, `class="pb-vod-down__intro"`) {
		t.Fatalf("gate must suppress the panel and intro: %s", out)
	}
}

func TestRenderGateCustomMessage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Popedom = Popedom{Code: 3, Msg: "会员专享"}
	out := render(t, cfg)
	if !strings.Contains(out, `data-popedom-code="3"`) {
		t.Fatalf("gate code missing: %s", out)
	}
	if !strings.Contains(out, "会员专享") {
		t.Fatalf("gate custom message missing: %s", out)
	}
	if strings.Contains(out, `data-lang="vod_down_no_permission"`) {
		t.Fatalf("custom gate message must not carry the default lang key: %s", out)
	}
}

func TestRenderNoGateForAllowedCode(t *testing.T) {
	for _, code := range []int{0, 1} {
		cfg := DefaultConfig()
		cfg.Popedom = Popedom{Code: code}
		cfg.Vod.DownList = []DownSource{{From: "HD", URLs: []DownURL{{Name: "1", URL: "/a"}}}}
		out := render(t, cfg)
		if strings.Contains(out, `class="pb-vod-down__gate"`) {
			t.Fatalf("code %d must not render the gate: %s", code, out)
		}
	}
}

// ---- escaping & hygiene ----------------------------------------------------

func TestRenderEscapesName(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{
		From: "HD",
		URLs: []DownURL{{Name: `<script>alert(1)</script>`, URL: "https://x.test/1"}},
	}}
	out := render(t, cfg)
	if strings.Contains(out, "<script>") {
		t.Fatalf("name must be escaped: %s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("name must be HTML-escaped: %s", out)
	}
}

func TestRenderEscapesURL(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{
		From: "HD",
		URLs: []DownURL{{Name: "1", URL: `javascript:alert(1)`}},
	}}
	out := render(t, cfg)
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("javascript: href must be neutralized: %s", out)
	}
}

func TestRenderEscapesSourceLabel(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{
		From: `<img src=x onerror=alert(1)>`,
		URLs: []DownURL{{Name: "1", URL: "https://x.test/1"}},
	}}
	out := render(t, cfg)
	if strings.Contains(out, "<img src=x") {
		t.Fatalf("source label must be escaped: %s", out)
	}
}

func TestRenderNoTemplateArtifacts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{From: "HD", URLs: []DownURL{{Name: "1", URL: "/a"}}}}
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Content = "剧情"
	out := render(t, cfg)
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_lazy_placeholder", "plain_text"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q: %s", forbidden, out)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Vod.DownList = []DownSource{{From: "HD", URLs: []DownURL{{Name: "1", URL: "/a"}}}}
	cfg.Vod.Pic = "pic.jpg"
	cfg.Vod.Content = "剧情"
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

// ---- plain_text helpers ----------------------------------------------------

func TestPlainText(t *testing.T) {
	cases := []struct {
		name     string
		in, want string
	}{
		{"empty", "", ""},
		{"strip tags", "<p>Hello <b>World</b></p>", "Hello World"},
		{"entity decode", "a&amp;b", "a&b"},
		{"two-round entity decode", "&amp;lt;", "<"},
		{"book-title angle brackets preserved", "<速度与激情>", "<速度与激情>"},
		{"NBSP", "a\xc2\xa0b", "a b"},
		{"ideographic space", "a\u3000b", "a b"},
		{"collapse whitespace", "a  b\nc\t d", "a b c d"},
		{"strip comment", "<!-- comment -->x", "x"},
	}
	for _, c := range cases {
		if got := plainText(c.in); got != c.want {
			t.Errorf("%s: plainText(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("hello", 3); got != "hel…" {
		t.Errorf("truncateRunes(hello,3) = %q, want hel…", got)
	}
	if got := truncateRunes("hello", 10); got != "hello" {
		t.Errorf("truncateRunes(hello,10) = %q, want hello", got)
	}
	if got := truncateRunes("你好世界", 2); got != "你好…" {
		t.Errorf("truncateRunes(你好世界,2) = %q, want 你好…", got)
	}
	if got := truncateRunes("你好", 2); got != "你好" {
		t.Errorf("truncateRunes(你好,2) = %q, want 你好", got)
	}
}
