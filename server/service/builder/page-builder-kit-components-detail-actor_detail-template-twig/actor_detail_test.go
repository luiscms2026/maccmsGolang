package actordetail

import (
	"bytes"
	"io"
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

// actorConfig returns a config with a minimal non-zero actor (id 1).
func actorConfig() Config {
	cfg := DefaultConfig()
	cfg.Actor = Actor{ID: 1, Name: "测试演员", Pic: "/pic/a.jpg", Content: "<p>简介内容</p>"}
	return cfg
}

// cardRenderer returns a CardRenderer emitting a fixed, already-escaped card
// fragment, mirroring the shared vod_card partial's output contract.
func cardRenderer(html string) CardRenderer {
	return func(w io.Writer, _ Item) error {
		_, err := io.WriteString(w, html)
		return err
	}
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "actor_detail" {
		t.Fatalf("ID = %q, want actor_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_actor_detail" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" {
		t.Fatalf("Category/Kind = %q/%q, want detail/detail", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if m.StyleMode != "peer_only" {
		t.Fatalf("StyleMode = %q, want peer_only", m.StyleMode)
	}
	if len(m.PeerStyles) != 1 || m.PeerStyles[0] != "shared/css/entity_detail.css" {
		t.Fatalf("PeerStyles = %v, want [shared/css/entity_detail.css]", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if got := m.Context.PageTypes; len(got) != 1 || got[0] != "detail" {
		t.Fatalf("PageTypes = %v, want [detail]", got)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("schema prop count = %d, want 4", len(s))
	}

	si := s["show_intro"]
	if si.Type != "boolean" || si.Trait != "show_intro" || si.Default != true {
		t.Fatalf("show_intro schema = %+v", si)
	}

	num := s["num"]
	if num.Type != "number" || num.Trait != "count" {
		t.Fatalf("num schema = %+v", num)
	}
	if num.Default != 12 {
		t.Fatalf("num default = %v, want 12", num.Default)
	}
	if num.Min == nil || *num.Min != 4 {
		t.Fatalf("num min = %v, want 4", num.Min)
	}
	if num.Max == nil || *num.Max != 48 {
		t.Fatalf("num max = %v, want 48", num.Max)
	}

	vt := s["vod_title"]
	if vt.Type != "string" || vt.Trait != "title" {
		t.Fatalf("vod_title schema = %+v", vt)
	}
	if vt.Default != "" {
		t.Fatalf("vod_title default = %v, want empty (component.json)", vt.Default)
	}

	vtl := s["vod_title_lang"]
	if vtl.Type != "string" || vtl.Trait != "title_lang" {
		t.Fatalf("vod_title_lang schema = %+v", vtl)
	}
	if vtl.Default != "string_xgtj" {
		t.Fatalf("vod_title_lang default = %v, want string_xgtj", vtl.Default)
	}
}

// ---- guard ---------------------------------------------------------------

func TestRenderNothingWhenNoActor(t *testing.T) {
	out := render(t, DefaultConfig()) // Actor.ID == 0
	if out != "" {
		t.Fatalf("actor_id=0 must render nothing, got %q", out)
	}
}

// ---- default structure ------------------------------------------------------

func TestRenderDefaultStructure(t *testing.T) {
	out := render(t, actorConfig())
	for _, want := range []string{
		`<div class="pb-entity-detail" data-component="actor_detail">`,
		`class="pb-entity-detail__crumb mac-crumb"`,
		`aria-label="breadcrumb"`,
		`data-lang="string_home"`,
		`data-lang="string_actor"`,
		`class="pb-entity-detail__crumb-cur"`,
		`class="pb-entity-detail__head"`,
		`class="pb-entity-detail__pic"`,
		`width="160" height="160"`,
		`decoding="async" fetchpriority="high"`,
		`class="pb-entity-detail__body"`,
		`class="pb-entity-detail__title"`,
		`class="pb-entity-detail__meta-dl"`,
		`id="actor-intro"`,
		`data-lang="string_intro_short"`,
		`class="pb-entity-detail__panel-body prose"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q", want)
		}
	}
	// no vod section without items
	if strings.Contains(out, `id="actor-vod"`) {
		t.Fatalf("default render must not render the vod section without items")
	}
}

func TestRenderCrumbAndHeaderValues(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Name = "周星驰"
	cfg.Actor.Pic = "/img/actor/1.jpg"
	out := render(t, cfg)
	if !strings.Contains(out, `<img data-cover src="/img/actor/1.jpg" alt="周星驰" width="160" height="160"`) {
		t.Fatalf("avatar img not rendered correctly: %q", out)
	}
	if !strings.Contains(out, `<h1 class="pb-entity-detail__title">周星驰</h1>`) {
		t.Fatalf("title not rendered correctly")
	}
	if !strings.Contains(out, `<span class="pb-entity-detail__crumb-cur">周星驰</span>`) {
		t.Fatalf("crumb current not rendered correctly")
	}
}

func TestRenderHomePathAndActorIndexDefaults(t *testing.T) {
	out := render(t, actorConfig())
	if !strings.Contains(out, `<a href="/" data-lang="string_home">首页</a>`) {
		t.Fatalf("default home path / not rendered")
	}
	if !strings.Contains(out, `<a href="/actor" data-lang="string_actor">明星</a>`) {
		t.Fatalf("default actor index /actor not rendered")
	}
}

func TestRenderHomePathAndActorIndexOverrides(t *testing.T) {
	cfg := actorConfig()
	cfg.HomePath = "/zh-Hans"
	cfg.ActorIndexURL = "/star"
	out := render(t, cfg)
	if !strings.Contains(out, `<a href="/zh-Hans" data-lang="string_home">首页</a>`) {
		t.Fatalf("home path override not rendered")
	}
	if !strings.Contains(out, `<a href="/star" data-lang="string_actor">明星</a>`) {
		t.Fatalf("actor index override not rendered")
	}
}

// ---- intro panel -------------------------------------------------------------

func TestRenderIntroShown(t *testing.T) {
	out := render(t, actorConfig()) // content = "<p>简介内容</p>"
	if !strings.Contains(out, `<div class="pb-entity-detail__panel-body prose"><p>简介内容</p></div>`) {
		t.Fatalf("intro panel body not rendered verbatim: %q", out)
	}
}

func TestRenderIntroHiddenWhenShowIntroFalse(t *testing.T) {
	cfg := actorConfig()
	cfg.Props.ShowIntro = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, `id="actor-intro"`) {
		t.Fatalf("show_intro=false must hide the intro panel")
	}
}

func TestRenderIntroHiddenWhenContentEmpty(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Content = "   "
	out := render(t, cfg)
	if strings.Contains(out, `id="actor-intro"`) {
		t.Fatalf("whitespace-only content must hide the intro panel")
	}
}

func TestRenderIntroHiddenWhenContentWhitespaceTrimmed(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Content = "\n\t<p>内容</p>\n"
	out := render(t, cfg)
	if !strings.Contains(out, `id="actor-intro"`) {
		t.Fatalf("non-whitespace-trimmed content must show the intro panel")
	}
}

// ---- meta rows --------------------------------------------------------------

func TestRenderMetaRowsPresent(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Area = "香港"
	cfg.Actor.Sex = "男"
	cfg.Actor.Birthday = "1962-06-22"
	cfg.Actor.Height = "174cm"
	cfg.Actor.Works = "喜剧之王"
	out := render(t, cfg)
	for _, want := range []string{
		`<dt data-lang="string_show_dq">地区</dt><dd>香港</dd>`,
		`<dt data-lang="string_actor_sex">性别</dt><dd>男</dd>`,
		`<dt data-lang="string_actor_birthday">生日</dt><dd>1962-06-22</dd>`,
		`<dt data-lang="string_actor_height">身高</dt><dd>174cm</dd>`,
		`<dt data-lang="string_actor_works">代表作</dt><dd>喜剧之王</dd>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("meta render missing %q", want)
		}
	}
}

func TestRenderMetaRowsAbsentWhenEmpty(t *testing.T) {
	out := render(t, actorConfig()) // no meta fields set
	for _, forbidden := range []string{
		`data-lang="string_show_dq"`,
		`data-lang="string_actor_sex"`,
		`data-lang="string_actor_birthday"`,
		`data-lang="string_actor_height"`,
		`data-lang="string_actor_works"`,
	} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("empty meta field must not render %q", forbidden)
		}
	}
}

// ---- vod section ------------------------------------------------------------

func TestRenderVodSection(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{map[string]any{"vod_id": 1}, map[string]any{"vod_id": 2}}
	cfg.Resolvers = &Resolvers{Card: cardRenderer(`<article class="pb-vod-card" data-id="1"></article>`)}
	out := render(t, cfg)
	if !strings.Contains(out, `id="actor-vod"`) {
		t.Fatalf("vod section must render when items exist")
	}
	if !strings.Contains(out, `class="pb-entity-detail__panel pb-entity-detail__vod pb-cover pb-cover--poster-h pb-cover--landscape"`) {
		t.Fatalf("vod section class (pb_cover_classes default) not rendered: %q", out)
	}
	if !strings.Contains(out, `<div class="bili-grid pb-entity-detail__grid">`) {
		t.Fatalf("vod grid not rendered")
	}
	if got := strings.Count(out, `<article class="pb-vod-card"`); got != 2 {
		t.Fatalf("card count = %d, want 2", got)
	}
}

func TestRenderNoVodSectionWhenEmpty(t *testing.T) {
	out := render(t, actorConfig()) // no items
	if strings.Contains(out, `id="actor-vod"`) || strings.Contains(out, "pb-entity-detail__vod") {
		t.Fatalf("empty items must not render the vod section")
	}
}

func TestRenderCardHTMLInjectedVerbatim(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"vo"}
	cfg.Resolvers = &Resolvers{Card: cardRenderer(`<article data-mid="1" data-id="42"><a href="/vod/42">某片</a></article>`)}
	out := render(t, cfg)
	if !strings.Contains(out, `<article data-mid="1" data-id="42"><a href="/vod/42">某片</a></article>`) {
		t.Fatalf("card HTML must be injected verbatim: %q", out)
	}
}

func TestRenderNilCardRendererYieldsEmptyItems(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"vo"}
	out := render(t, cfg)
	// the section still renders (items non-empty) but each card is empty
	if !strings.Contains(out, `id="actor-vod"`) {
		t.Fatalf("vod section must render when items exist even with nil card renderer")
	}
	if !strings.Contains(out, `<div class="bili-grid pb-entity-detail__grid">`) {
		t.Fatalf("grid must render")
	}
}

// ---- vod title + i18n ---------------------------------------------------------

func TestRenderVodTitleDefaultWithDataLang(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"vo"}
	out := render(t, cfg)
	// default title 相关推荐 matches string_xgtj -> data-lang attached
	if !strings.Contains(out, `<h2 class="pb-entity-detail__panel-title" data-lang="string_xgtj">相关推荐</h2>`) {
		t.Fatalf("default vod title with data-lang not rendered: %q", out)
	}
}

func TestRenderVodTitleCustomDropsDataLang(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"vo"}
	cfg.Props.VodTitle = "他的作品"
	cfg.Props.VodTitleLang = "string_xgtj"
	out := render(t, cfg)
	if !strings.Contains(out, `<h2 class="pb-entity-detail__panel-title">他的作品</h2>`) {
		t.Fatalf("custom vod title must drop data-lang: %q", out)
	}
	if strings.Contains(out, `data-lang="string_xgtj"`) {
		t.Fatalf("custom title must not carry data-lang=string_xgtj")
	}
}

func TestRenderVodTitleEmptyLangDropsDataLang(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"vo"}
	cfg.Props.VodTitle = "他的作品"
	cfg.Props.VodTitleLang = ""
	out := render(t, cfg)
	if !strings.Contains(out, `<h2 class="pb-entity-detail__panel-title">他的作品</h2>`) {
		t.Fatalf("empty lang must render title without data-lang")
	}
	if strings.Contains(out, `data-lang="string_xgtj"`) {
		t.Fatalf("empty lang must not carry data-lang")
	}
}

// ---- resolvers ----------------------------------------------------------------

func TestRenderImgURLResolver(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Pic = "actor/1.jpg"
	cfg.Resolvers = &Resolvers{ImgURL: func(p string) string { return "https://cdn.test/" + p }}
	out := render(t, cfg)
	if !strings.Contains(out, `src="https://cdn.test/actor/1.jpg"`) {
		t.Fatalf("ImgURL resolver not applied: %q", out)
	}
}

func TestRenderEmptyPicNoSrcFallback(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Pic = "   "
	out := render(t, cfg)
	if !strings.Contains(out, `src=""`) {
		t.Fatalf("empty pic must render empty src: %q", out)
	}
}

// ---- escaping ---------------------------------------------------------------

func TestRenderEscapesActorName(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Name = `<script>alert(1)</script>`
	out := render(t, cfg)
	if strings.Contains(out, "<script>alert(1)</script>") {
		t.Fatalf("actor name must be escaped, got raw <script>")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("actor name must be HTML-escaped")
	}
}

func TestRenderEscapesMeta(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Area = `<img src=x onerror=alert(1)>`
	out := render(t, cfg)
	if strings.Contains(out, `<dd><img src=x onerror=alert(1)></dd>`) {
		t.Fatalf("meta value must be escaped, got raw <img>")
	}
}

func TestRenderNeutralizesJavascriptURL(t *testing.T) {
	cfg := actorConfig()
	cfg.Actor.Pic = `javascript:alert(1)`
	out := render(t, cfg)
	if strings.Contains(out, `src="javascript:`) {
		t.Fatalf("javascript: src must be neutralized")
	}
}

func TestRenderNeutralizesJavascriptHref(t *testing.T) {
	cfg := actorConfig()
	cfg.ActorIndexURL = `javascript:alert(1)`
	out := render(t, cfg)
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("javascript: href must be neutralized")
	}
}

// ---- validation --------------------------------------------------------------

func TestValidateNum(t *testing.T) {
	cases := []struct {
		num int
		ok  bool
	}{
		{0, true},
		{4, true},
		{12, true},
		{48, true},
		{3, false},
		{49, false},
		{-1, false},
	}
	for _, c := range cases {
		err := (Props{Num: c.num}).Validate()
		if c.ok && err != nil {
			t.Fatalf("num %d: unexpected error %v", c.num, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("num %d: expected error, got nil", c.num)
		}
	}
}

func TestNormalizeDefaults(t *testing.T) {
	p := (Props{}).Normalize()
	if p.ShowIntro == nil || !*p.ShowIntro {
		t.Fatalf("ShowIntro not defaulted to true")
	}
	if p.Num != 12 {
		t.Fatalf("Num = %d, want 12", p.Num)
	}
	if p.VodTitle != "相关推荐" {
		t.Fatalf("VodTitle = %q, want 相关推荐", p.VodTitle)
	}
	if p.VodTitleLang != "string_xgtj" {
		t.Fatalf("VodTitleLang = %q, want string_xgtj", p.VodTitleLang)
	}
}

func TestNormalizeExplicitFalsePreserved(t *testing.T) {
	p := (Props{ShowIntro: boolPtr(false)}).Normalize()
	if p.ShowIntro == nil || *p.ShowIntro {
		t.Fatalf("explicit false must be preserved")
	}
}

// ---- i18n key -------------------------------------------------------------

func TestDefaultI18nKey(t *testing.T) {
	cases := []struct {
		text, key string
		want      string
	}{
		{"相关推荐", "string_xgtj", "string_xgtj"},       // still the default text -> key
		{"他的作品", "string_xgtj", ""},                  // customized -> no key
		{"", "string_xgtj", "string_xgtj"},           // empty text -> key (defensive)
		{"相关推荐", "", ""},                             // empty key -> ""
		{"  相关推荐  ", " string_xgtj ", "string_xgtj"}, // trims
		{"foo", "foo", "foo"},                        // unknown key, text == key -> key
		{"foo", "bar", ""},                           // unknown key, text != key -> ""
	}
	for _, c := range cases {
		if got := DefaultI18nKey(c.text, c.key); got != c.want {
			t.Fatalf("DefaultI18nKey(%q,%q) = %q, want %q", c.text, c.key, got, c.want)
		}
	}
}

func TestI18nKeyResolverOverride(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"vo"}
	cfg.Props.VodTitle = "自定义"
	cfg.Props.VodTitleLang = "string_xgtj"
	cfg.Resolvers = &Resolvers{I18nKey: func(text, key string) string {
		if text == "自定义" {
			return key // pretend the custom text is still a known i18n value
		}
		return ""
	}}
	out := render(t, cfg)
	if !strings.Contains(out, `<h2 class="pb-entity-detail__panel-title" data-lang="string_xgtj">自定义</h2>`) {
		t.Fatalf("I18nKey resolver override not applied: %q", out)
	}
}

// ---- hygiene -------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	cfg := actorConfig()
	cfg.Items = []Item{"a", "b"}
	cfg.Resolvers = &Resolvers{Card: cardRenderer(`<article class="pb-vod-card"></article>`)}
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, actorConfig())
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_url(", "mac_vod(", "mac_i18n_key("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
