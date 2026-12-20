package roledetail

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_num_bounds", testValidate)
	t.Run("normalize_default_chain", testNormalize)
	t.Run("render_positive_full", testRenderFull)
	t.Run("render_positive_actor_links", testRenderActorLinks)
	t.Run("render_positive_data_lang", testRenderDataLang)
	t.Run("render_positive_show_intro_false", testRenderShowIntroFalse)
	t.Run("render_negative_zero_role_id", testRenderZeroRoleID)
	t.Run("render_negative_no_optional_sections", testRenderNoOptional)
	t.Run("render_negative_empty_content_hides_intro", testRenderEmptyContent)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_positive_content_raw", testRenderContentRaw)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// baseConfig returns a Config for a populated role with two related vods and a
// card resolver that renders a deterministic card.
func baseConfig() Config {
	cfg := DefaultConfig()
	cfg.Context = Context{
		RoleID:      9,
		RolePic:     "role-9.jpg",
		RoleName:    "测试角色",
		RoleActor:   "张三,李四",
		RoleRemarks: "主演",
		RoleContent: "<p>角色介绍</p>",
	}
	cfg.Vods = []Item{101, 202}
	cfg.Card = func(w io.Writer, item Item) error {
		_, err := fmt.Fprintf(w, `<article class="pb-vod-card" data-id="%v"></article>`, item)
		return err
	}
	return cfg
}

func actorLinks(actor string) ActorLinks {
	return func(w io.Writer, actor string) error {
		for _, name := range strings.Split(actor, ",") {
			if _, err := fmt.Fprintf(w,
				`<a href="/vod/search?actor=%s" target="_blank">%s</a>&nbsp;`, name, name); err != nil {
				return err
			}
		}
		return nil
	}
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("Schema() = %d entries, want 4", len(s))
	}
	checks := []struct {
		name, typ, trait string
		def              any
		min, max         *int
	}{
		{"show_intro", "boolean", "show_intro", true, nil, nil},
		{"num", "number", "count", DefaultNum, intPtr(NumMin), intPtr(NumMax)},
		{"vod_title", "string", "title", "", nil, nil},
		{"vod_title_lang", "string", "title_lang", DefaultVodTitleLang, nil, nil},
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
		if (e.Min == nil) != (c.min == nil) || (e.Min != nil && c.min != nil && *e.Min != *c.min) {
			t.Errorf("props.%s.min = %v, want %v", c.name, e.Min, c.min)
		}
		if (e.Max == nil) != (c.max == nil) || (e.Max != nil && c.max != nil && *e.Max != *c.max) {
			t.Errorf("props.%s.max = %v, want %v", c.name, e.Max, c.max)
		}
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "role_detail" {
		t.Fatalf("ID = %q, want role_detail", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_role_detail" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_role_detail", m.LabelKey)
	}
	if m.Category != "detail" || m.Kind != "detail" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want detail/detail/false", m.Category, m.Kind, m.Palette)
	}
	if len(m.PeerStyles) != 1 || m.PeerStyles[0] != "shared/css/entity_detail.css" {
		t.Fatalf("peer_styles = %v, want [shared/css/entity_detail.css]", m.PeerStyles)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 4 {
		t.Fatalf("meta props = %d, want 4", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "detail" {
		t.Fatalf("pageTypes = %v, want [detail]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if !p.ShowIntro || p.Num != DefaultNum || p.VodTitle != "" || p.VodTitleLang != DefaultVodTitleLang {
		t.Fatalf("DefaultProps() = %+v, want {true 12 \"\" string_xgtj}", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	for _, n := range []int{NumMin, 8, NumMax} {
		if err := (Props{ShowIntro: true, Num: n}).Validate(); err != nil {
			t.Errorf("Props{num:%d}.Validate() = %v, want nil", n, err)
		}
	}
	for _, n := range []int{NumMin - 1, 0, NumMax + 1, -3} {
		if err := (Props{ShowIntro: true, Num: n}).Validate(); err == nil {
			t.Errorf("Props{num:%d}.Validate() = nil, want error", n)
		}
	}
}

func testNormalize(t *testing.T) {
	cases := []struct {
		in   Props
		want Props
	}{
		{Props{ShowIntro: false, Num: 0, VodTitle: "", VodTitleLang: ""},
			Props{ShowIntro: false, Num: DefaultNum, VodTitle: VodTitleFallback, VodTitleLang: DefaultVodTitleLang}},
		{Props{ShowIntro: true, Num: -7, VodTitle: "自定义标题", VodTitleLang: "my_key"},
			Props{ShowIntro: true, Num: DefaultNum, VodTitle: "自定义标题", VodTitleLang: "my_key"}},
		// whitespace-only title is not "empty" in Twig |default semantics.
		{Props{ShowIntro: true, Num: 8, VodTitle: "  ", VodTitleLang: ""},
			Props{ShowIntro: true, Num: 8, VodTitle: "  ", VodTitleLang: DefaultVodTitleLang}},
		// num above max is passed through (min/max are schema, not render, bounds).
		{Props{ShowIntro: true, Num: 99, VodTitle: "", VodTitleLang: ""},
			Props{ShowIntro: true, Num: 99, VodTitle: VodTitleFallback, VodTitleLang: DefaultVodTitleLang}},
	}
	for i, c := range cases {
		if got := NormalizeProps(c.in); got != c.want {
			t.Errorf("case %d: NormalizeProps(%+v) = %+v, want %+v", i, c.in, got, c.want)
		}
	}
}

func testRenderFull(t *testing.T) {
	out := render(t, baseConfig())

	for _, want := range []string{
		`<div class="pb-entity-detail" data-component="role_detail">`,
		// breadcrumb.
		`<a href="/" data-lang="string_home">首页</a>`,
		`<a href="/role" data-lang="string_role">角色</a>`,
		`<span class="pb-entity-detail__crumb-cur">测试角色</span>`,
		// header.
		`<div class="pb-entity-detail__pic" data-label="测试角色">`,
		`<img src="role-9.jpg" alt="测试角色" width="180" height="180" decoding="async" fetchpriority="high" loading="eager" onerror="this.classList.add('is-broken'); this.removeAttribute('src');">`,
		`<h1 class="pb-entity-detail__title">测试角色</h1>`,
		// meta.
		`<dt data-lang="site_map_actor">演员</dt>`,
		`<dt data-lang="mall_remarks">备注</dt><dd>主演</dd>`,
		// intro.
		`<section class="pb-entity-detail__panel" id="role-intro">`,
		`<div class="pb-entity-detail__panel-body prose"><p>角色介绍</p></div>`,
		// vod panel with the constant cover classes and default title.
		`<section class="pb-entity-detail__panel pb-entity-detail__vod pb-cover pb-cover--poster-h pb-cover--landscape" id="role-vod">`,
		`<h2 class="pb-entity-detail__panel-title">相关推荐</h2>`,
		`<div class="bili-grid pb-entity-detail__grid">`,
		`<article class="pb-vod-card" data-id="101"></article>`,
		`<article class="pb-vod-card" data-id="202"></article>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("full output missing %q:\n%s", want, out)
		}
	}
	// Default props → title is the fallback, LangKnown nil → no data-lang.
	if strings.Contains(out, `data-lang="string_xgtj"`) {
		t.Errorf("nil LangKnown must not emit data-lang:\n%s", out)
	}
}

func testRenderActorLinks(t *testing.T) {
	cfg := baseConfig()
	cfg.ActorLinks = actorLinks("")
	out := render(t, cfg)

	for _, want := range []string{
		`<dd><a href="/vod/search?actor=张三" target="_blank">张三</a>&nbsp;<a href="/vod/search?actor=李四" target="_blank">李四</a>&nbsp;</dd>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("actor-links output missing %q:\n%s", want, out)
		}
	}

	// nil resolver degrades to the escaped actor name text.
	cfg.ActorLinks = nil
	out = render(t, cfg)
	if !strings.Contains(out, `<dd>张三,李四</dd>`) {
		t.Errorf("nil ActorLinks should degrade to escaped text, got:\n%s", out)
	}
	if strings.Contains(out, "vod/search") {
		t.Errorf("nil ActorLinks must not render links:\n%s", out)
	}
}

func testRenderDataLang(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.VodTitle = "相关推荐"
	cfg.Props.VodTitleLang = "string_xgtj"
	cfg.LangKnown = func(title, lang string) bool { return lang == "string_xgtj" }
	out := render(t, cfg)
	if !strings.Contains(out, `<h2 class="pb-entity-detail__panel-title" data-lang="string_xgtj">相关推荐</h2>`) {
		t.Errorf("known i18n key should emit data-lang:\n%s", out)
	}

	// LangKnown false → no data-lang.
	cfg.LangKnown = func(title, lang string) bool { return false }
	out = render(t, cfg)
	if strings.Contains(out, `data-lang="string_xgtj"`) {
		t.Errorf("unknown i18n key must not emit data-lang:\n%s", out)
	}
	if !strings.Contains(out, `<h2 class="pb-entity-detail__panel-title">相关推荐</h2>`) {
		t.Errorf("title should still render without data-lang:\n%s", out)
	}
}

func testRenderShowIntroFalse(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.ShowIntro = false
	out := render(t, cfg)

	if strings.Contains(out, "role-intro") || strings.Contains(out, "角色介绍") {
		t.Errorf("show_intro=false must hide the intro panel:\n%s", out)
	}
	// Everything else still renders.
	if !strings.Contains(out, `data-component="role_detail"`) || !strings.Contains(out, `id="role-vod"`) {
		t.Errorf("show_intro=false should not drop the rest:\n%s", out)
	}
}

func testRenderZeroRoleID(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.RoleID = 0
	out := render(t, cfg)
	if out != "" {
		t.Fatalf("zero RoleID should render nothing, got:\n%s", out)
	}
}

func testRenderNoOptional(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context = Context{RoleID: 5, RolePic: "r5.jpg", RoleName: "无名角色"}
	out := render(t, cfg)

	// breadcrumb + header still render.
	for _, want := range []string{
		`data-component="role_detail"`,
		`<span class="pb-entity-detail__crumb-cur">无名角色</span>`,
		`<img src="r5.jpg" alt="无名角色"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no-optional output missing %q:\n%s", want, out)
		}
	}
	// No actor/remarks meta, no intro, no vod panel.
	for _, forbidden := range []string{
		"site_map_actor", "mall_remarks", "role-intro", "role-vod", "pb-entity-detail__grid",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("no-optional output must not contain %q:\n%s", forbidden, out)
		}
	}
}

func testRenderEmptyContent(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.RoleContent = "   \n\t  " // whitespace-only → intro hidden
	out := render(t, cfg)

	if strings.Contains(out, "role-intro") {
		t.Errorf("whitespace-only role_content must hide the intro panel:\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.RoleName = `<img src=x onerror=alert(1)>`
	cfg.Context.RolePic = `"><svg onload=alert(1)>`
	cfg.Context.RoleActor = `<script>alert(1)</script>`
	cfg.Context.RoleRemarks = `</dd><script>alert(1)</script>`
	cfg.Context.RoleContent = ""
	out := render(t, cfg)

	for _, forbidden := range []string{
		`<img src=x onerror=alert(1)>`,
		`"><svg onload=alert(1)>`,
		`<script>alert(1)</script>`,
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("hostile input was not escaped: %q present in:\n%s", forbidden, out)
		}
	}
	// The hostile strings are neutralised to escaped entities.
	if !strings.Contains(out, "&lt;img") || !strings.Contains(out, "&lt;script") {
		t.Errorf("expected escaped entities (&lt;img / &lt;script) in output:\n%s", out)
	}
}

func testRenderContentRaw(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.RoleContent = `<p>富文本 <b>加粗</b></p>`
	out := render(t, cfg)

	// v11 `{{ obj.role_content|raw }}`: content is emitted verbatim (admin-authored
	// rich text), unlike role_name which is escaped.
	if !strings.Contains(out, `<div class="pb-entity-detail__panel-body prose"><p>富文本 <b>加粗</b></p></div>`) {
		t.Errorf("role_content should be emitted raw:\n%s", out)
	}
}
