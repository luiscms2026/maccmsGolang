package pagehero

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p Props, r *Resolvers) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p, r); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// stubI18n returns an I18nKey resolver that reports the key as "still default"
// only for keys in known (the default-Chinese table the SSR/theme layer owns).
func stubI18n(known ...string) *Resolvers {
	set := make(map[string]struct{}, len(known))
	for _, k := range known {
		set[k] = struct{}{}
	}
	return &Resolvers{I18nKey: func(text, key string) string {
		if _, ok := set[key]; ok {
			return key
		}
		return ""
	}}
}

// ---- schema / metadata ------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "page_hero" {
		t.Fatalf("ID = %q, want page_hero", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_page_hero" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "heading" {
		t.Fatalf("Category/Kind = %q/%q, want layout/heading", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (component.json palette)")
	}
	if !reflect.DeepEqual(m.PeerStyles, []string{}) {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	wantPages := []string{"home", "list", "detail", "play", "special", "member", "gbook"}
	if !reflect.DeepEqual(m.Context.PageTypes, wantPages) {
		t.Fatalf("PageTypes = %v, want %v", m.Context.PageTypes, wantPages)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Context.Requires)
	}
}

func TestSchemaPropsMirrorComponentJSON(t *testing.T) {
	s := Schema()
	if len(s) != 7 {
		t.Fatalf("schema prop count = %d, want 7", len(s))
	}
	for _, key := range []string{"kicker", "kicker_lang", "title_lang", "title_id", "desc"} {
		if s[key].Type != "string" || s[key].Default != "" {
			t.Fatalf("%s schema = %+v, want string default \"\"", key, s[key])
		}
	}
	title := s["title"]
	if title.Type != "string" || title.Default != "" || title.Trait != "title" {
		t.Fatalf("title schema = %+v, want string default \"\" trait title", title)
	}
	actions := s["actions"]
	if actions.Type != "array" {
		t.Fatalf("actions schema = %+v, want type array", actions)
	}
	if actions.Default == nil {
		t.Fatalf("actions default must be an empty array, got nil")
	}
	if got, ok := actions.Default.([]any); !ok || len(got) != 0 {
		t.Fatalf("actions default = %#v, want empty []any", actions.Default)
	}
}

func TestDefaultPropsValid(t *testing.T) {
	p := DefaultProps()
	if !reflect.DeepEqual(p, Props{}) {
		t.Fatalf("DefaultProps = %+v, want zero Props", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps invalid: %v", err)
	}
	// page_hero has no bounds/enums: any Props is valid.
	if err := (Props{Kicker: "x", Actions: []Action{{Variant: "ghost"}}}).Validate(); err != nil {
		t.Fatalf("arbitrary Props must validate: %v", err)
	}
}

// ---- default / empty render -------------------------------------------------

func TestRenderEmptyProps(t *testing.T) {
	out := render(t, DefaultProps(), nil)
	if !strings.Contains(out, `<header class="pb-page-hero" data-component="page_hero">`) {
		t.Fatalf("root header missing:\n%s", out)
	}
	for _, forbidden := range []string{
		`class="pb-page-hero__kicker"`,
		`class="pb-page-hero__title"`,
		`class="pb-page-hero__desc"`,
		`class="pb-page-hero__actions"`,
		`class="pb-page-hero__btn`,
	} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("empty render must not contain %q:\n%s", forbidden, out)
		}
	}
}

func TestRenderFullProps(t *testing.T) {
	p := Props{
		Kicker: "最新上映",
		Title:  "2024 年度片单",
		Desc:   "精选内容",
		Actions: []Action{
			{Label: "立即观看", Href: "/vod"},
			{Label: "更多", Variant: "ghost"},
		},
	}
	out := render(t, p, nil)
	for _, want := range []string{
		`<p class="pb-page-hero__kicker">最新上映</p>`,
		`<h1 class="pb-page-hero__title">2024 年度片单</h1>`,
		`<p class="pb-page-hero__desc">精选内容</p>`,
		`<div class="pb-page-hero__actions">`,
		`<a class="pb-page-hero__btn" href="/vod">立即观看</a>`,
		`<a class="pb-page-hero__btn pb-page-hero__btn--ghost" href="#">更多</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("full render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderGhostVariantOnly(t *testing.T) {
	p := Props{Actions: []Action{
		{Variant: "ghost", Label: "a"},
		{Variant: "primary", Label: "b"},
		{Variant: "", Label: "c"},
		{Variant: "other", Label: "d"},
	}}
	out := render(t, p, nil)
	if got := strings.Count(out, "pb-page-hero__btn--ghost"); got != 1 {
		t.Fatalf("ghost modifier count = %d, want 1 (only variant==ghost):\n%s", got, out)
	}
	if !strings.Contains(out, `<a class="pb-page-hero__btn pb-page-hero__btn--ghost" href="#">a</a>`) {
		t.Fatalf("ghost action wrong:\n%s", out)
	}
	for _, lbl := range []string{"b", "c", "d"} {
		if !strings.Contains(out, `>`+lbl+`</a>`) {
			t.Fatalf("non-ghost action %q missing or wrong:\n%s", lbl, out)
		}
	}
}

func TestRenderActionHrefDefault(t *testing.T) {
	p := Props{Actions: []Action{{Label: "无 href"}}}
	out := render(t, p, nil)
	if !strings.Contains(out, `<a class="pb-page-hero__btn" href="#">无 href</a>`) {
		t.Fatalf("empty href must fall back to #:\n%s", out)
	}
}

func TestRenderActionRelAndLang(t *testing.T) {
	p := Props{Actions: []Action{{Label: "外链", Href: "https://x.example", Rel: "nofollow noopener", Lang: "string_more"}}}
	out := render(t, p, nil)
	if !strings.Contains(out, `<a class="pb-page-hero__btn" href="https://x.example" data-lang="string_more" rel="nofollow noopener">外链</a>`) {
		t.Fatalf("rel/lang attributes wrong:\n%s", out)
	}
	// empty rel/lang are omitted entirely.
	p = Props{Actions: []Action{{Label: "x"}}}
	out = render(t, p, nil)
	if strings.Contains(out, " rel=") || strings.Contains(out, " data-lang=") {
		t.Fatalf("empty rel/lang must be omitted:\n%s", out)
	}
}

func TestRenderActionEmptyItemsStillRender(t *testing.T) {
	// Twig `{% if actions %}` is truthy for a non-empty array even when every
	// item is empty, so a [{}] actions array renders the actions row with one
	// empty link (href "#", empty label).
	p := Props{Actions: []Action{{}}}
	out := render(t, p, nil)
	if !strings.Contains(out, `<div class="pb-page-hero__actions">`) {
		t.Fatalf("non-empty actions array must render the row:\n%s", out)
	}
	if !strings.Contains(out, `<a class="pb-page-hero__btn" href="#"></a>`) {
		t.Fatalf("empty action must render an empty link with href #:\n%s", out)
	}
}

// ---- title id / i18n (data-lang) --------------------------------------------

func TestRenderTitleID(t *testing.T) {
	p := Props{Title: "标题", TitleID: "hero-title"}
	out := render(t, p, nil)
	if !strings.Contains(out, `<h1 class="pb-page-hero__title" id="hero-title">标题</h1>`) {
		t.Fatalf("title id missing:\n%s", out)
	}
	// empty title_id omits the id attribute.
	p = Props{Title: "标题"}
	out = render(t, p, nil)
	if strings.Contains(out, " id=") {
		t.Fatalf("empty title_id must omit id:\n%s", out)
	}
}

func TestRenderDataLangWhenStillDefault(t *testing.T) {
	r := stubI18n("string_hero_title", "string_hero_kicker")
	p := Props{
		Kicker:     "最新上映",
		KickerLang: "string_hero_kicker",
		Title:      "片单",
		TitleLang:  "string_hero_title",
	}
	out := render(t, p, r)
	if !strings.Contains(out, `<p class="pb-page-hero__kicker" data-lang="string_hero_kicker">最新上映</p>`) {
		t.Fatalf("kicker data-lang missing:\n%s", out)
	}
	if !strings.Contains(out, `<h1 class="pb-page-hero__title" data-lang="string_hero_title">片单</h1>`) {
		t.Fatalf("title data-lang missing:\n%s", out)
	}
}

func TestRenderNoDataLangWhenCustomizedOrUnknown(t *testing.T) {
	// Unknown key -> mac_i18n_key returns "" -> no data-lang.
	r := stubI18n("string_known")
	p := Props{Kicker: "自定义", KickerLang: "string_unknown", Title: "标题", TitleLang: "string_unknown"}
	out := render(t, p, r)
	if strings.Contains(out, " data-lang=") {
		t.Fatalf("unknown i18n key must not attach data-lang:\n%s", out)
	}

	// nil resolver (i18n unavailable) -> never attach data-lang.
	p = Props{Kicker: "最新上映", KickerLang: "string_known"}
	out = render(t, p, nil)
	if strings.Contains(out, " data-lang=") {
		t.Fatalf("nil resolver must not attach data-lang:\n%s", out)
	}

	// empty *_lang key -> no data-lang even with a resolver.
	p = Props{Kicker: "最新上映", KickerLang: ""}
	out = render(t, p, stubI18n("string_known"))
	if strings.Contains(out, " data-lang=") {
		t.Fatalf("empty *_lang key must not attach data-lang:\n%s", out)
	}
}

func TestRenderActionLangIsVerbatim(t *testing.T) {
	// Unlike kicker/title, action data-lang is attached verbatim from a.lang
	// without any mac_i18n_key gate, even when no resolver is present.
	p := Props{Actions: []Action{{Label: "更多", Lang: "string_more"}}}
	out := render(t, p, nil)
	if !strings.Contains(out, `data-lang="string_more"`) {
		t.Fatalf("action lang must be attached verbatim:\n%s", out)
	}
}

// ---- escaping ---------------------------------------------------------------

func TestRenderEscapesText(t *testing.T) {
	p := Props{
		Kicker: `<script>alert(1)</script>`,
		Title:  `<img src=x onerror=alert(2)>`,
		Desc:   `<b>bold</b>`,
	}
	out := render(t, p, nil)
	for _, forbidden := range []string{"<script>", "<img src=x", "<b>"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("raw markup %q must be escaped:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("kicker must be HTML-escaped:\n%s", out)
	}
}

func TestRenderEscapesAttributes(t *testing.T) {
	p := Props{
		Title:      "标题",
		TitleID:    `x" onmouseover="alert(1)`,
		TitleLang:  `y" onfocus="z`,
		Kicker:     "最新",
		KickerLang: `a" b`,
	}
	out := render(t, p, stubI18n(`y" onfocus="z`, `a" b`))
	if strings.Contains(out, `onmouseover="`) || strings.Contains(out, `onfocus="`) {
		t.Fatalf("attribute injection must be escaped:\n%s", out)
	}
	if !strings.Contains(out, "&#34;") {
		t.Fatalf("quotes must be attribute-escaped:\n%s", out)
	}
}

func TestRenderNeutralizesJavascriptHref(t *testing.T) {
	p := Props{Actions: []Action{{Label: "x", Href: "javascript:alert(1)"}}}
	out := render(t, p, nil)
	if strings.Contains(out, `href="javascript:`) {
		t.Fatalf("javascript: href must be neutralized:\n%s", out)
	}
	if !strings.Contains(out, "#ZgotmplZ") {
		t.Fatalf("unsafe href must be neutralized to #ZgotmplZ:\n%s", out)
	}
}

// ---- hygiene -----------------------------------------------------------------

func TestRenderDeterministic(t *testing.T) {
	p := Props{
		Kicker: "最新上映", KickerLang: "k", Title: "片单", TitleLang: "t",
		TitleID: "id", Desc: "d",
		Actions: []Action{{Label: "a", Href: "/x", Lang: "l", Rel: "nofollow"}, {Label: "b", Variant: "ghost"}},
	}
	r := stubI18n("k", "t")
	first := render(t, p, r)
	for i := 0; i < 3; i++ {
		if got := render(t, p, r); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	out := render(t, Props{Kicker: "k", Title: "t", Actions: []Action{{Label: "a"}}}, stubI18n("x"))
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_i18n_key(", "|default"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q:\n%s", forbidden, out)
		}
	}
}
