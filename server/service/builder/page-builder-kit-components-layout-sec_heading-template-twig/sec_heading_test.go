package secheading

import (
	"bytes"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("normalize_default_chain", testNormalize)
	t.Run("render_positive_default", testRenderDefault)
	t.Run("render_positive_title", testRenderTitle)
	t.Run("render_positive_total", testRenderTotal)
	t.Run("render_positive_total_zero", testRenderTotalZero)
	t.Run("render_positive_unit_data_lang", testRenderUnitDataLang)
	t.Run("render_positive_title_data_lang", testRenderTitleDataLang)
	t.Run("render_negative_no_total", testRenderNoTotal)
	t.Run("render_negative_unknown_i18n", testRenderUnknownI18n)
	t.Run("render_negative_nil_resolver", testRenderNilResolver)
	t.Run("render_negative_empty_lang", testRenderEmptyLang)
	t.Run("render_negative_escapes", testRenderEscapes)
	t.Run("render_negative_escapes_attributes", testRenderEscapesAttributes)
	t.Run("render_deterministic", testRenderDeterministic)
	t.Run("render_no_template_artifacts", testRenderNoArtifacts)
}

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

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 3 {
		t.Fatalf("Schema() = %d entries, want 3", len(s))
	}
	checks := []struct {
		name, typ, trait string
		def              any
	}{
		{"title", "string", "title", ""},
		{"unit", "string", "unit", DefaultUnit},
		{"title_lang", "string", "", ""},
	}
	for _, c := range checks {
		e, ok := s[c.name]
		if !ok {
			t.Fatalf("Schema() missing prop %q", c.name)
		}
		if e.Type != c.typ || e.Trait != c.trait || e.Default != c.def {
			t.Errorf("props.%s = {type:%q trait:%q default:%v}, want {type:%q trait:%q default:%v}",
				c.name, e.Type, e.Trait, e.Default, c.typ, c.trait, c.def)
		}
	}
	// unit_lang and total are runtime-injected and must not leak into the schema.
	for _, k := range []string{"unit_lang", "total"} {
		if _, ok := s[k]; ok {
			t.Fatalf("schema must not declare runtime-injected prop %q", k)
		}
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "sec_heading" {
		t.Fatalf("ID = %q, want sec_heading", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_sec_heading" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "heading" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want layout/heading/false", m.Category, m.Kind, m.Palette)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want []", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v", m.Assets)
	}
	if len(m.Props) != 3 {
		t.Fatalf("meta props = %d, want 3", len(m.Props))
	}
	if len(m.Context.PageTypes) != 3 || m.Context.PageTypes[0] != "home" || m.Context.PageTypes[1] != "list" || m.Context.PageTypes[2] != "detail" {
		t.Fatalf("pageTypes = %v, want [home list detail]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Title != "" || p.Unit != DefaultUnit || p.TitleLang != "" || p.UnitLang != DefaultUnitLang || p.Total != "" {
		t.Fatalf("DefaultProps() = %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testNormalize(t *testing.T) {
	cases := []struct {
		in   Props
		want Props
	}{
		{Props{}, Props{Unit: DefaultUnit, UnitLang: DefaultUnitLang}},
		{Props{Title: "t", Unit: "个", UnitLang: "my_key", Total: "5"},
			Props{Title: "t", Unit: "个", UnitLang: "my_key", Total: "5"}},
		// whitespace-only unit is not "empty" in Twig |default semantics.
		{Props{Unit: "  "}, Props{Unit: "  ", UnitLang: DefaultUnitLang}},
	}
	for i, c := range cases {
		if got := NormalizeProps(c.in); got != c.want {
			t.Errorf("case %d: NormalizeProps(%+v) = %+v, want %+v", i, c.in, got, c.want)
		}
	}
}

func testRenderDefault(t *testing.T) {
	out := render(t, DefaultProps(), nil)
	for _, want := range []string{
		`<h2 class="pb-sec-heading">`,
		`<span></span>`,
		`</h2>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "<small>") {
		t.Fatalf("default render must not emit <small>:\n%s", out)
	}
}

func testRenderTitle(t *testing.T) {
	p := DefaultProps()
	p.Title = "排行榜"
	out := render(t, p, nil)
	if !strings.Contains(out, `<span>排行榜</span>`) {
		t.Fatalf("title render missing heading text:\n%s", out)
	}
}

func testRenderTotal(t *testing.T) {
	p := DefaultProps()
	p.Title = "本周热门"
	p.Total = "20"
	out := render(t, p, nil)
	if !strings.Contains(out, `<small>20 <span>条</span></small>`) {
		t.Fatalf("total render missing counter:\n%s", out)
	}
}

func testRenderTotalZero(t *testing.T) {
	// Twig `props.total is defined and props.total != ''`: a "0" total is
	// defined and non-empty, so it renders (unlike an empty string).
	p := DefaultProps()
	p.Title = "本周热门"
	p.Total = "0"
	out := render(t, p, nil)
	if !strings.Contains(out, `<small>0 <span>条</span></small>`) {
		t.Fatalf("zero total must render:\n%s", out)
	}
}

func testRenderUnitDataLang(t *testing.T) {
	p := DefaultProps()
	p.Title = "本周热门"
	p.Total = "20"
	r := stubI18n(DefaultUnitLang)
	out := render(t, p, r)
	if !strings.Contains(out, `<small>20 <span data-lang="string_gbook_t">条</span></small>`) {
		t.Fatalf("unit data-lang missing:\n%s", out)
	}
}

func testRenderTitleDataLang(t *testing.T) {
	p := DefaultProps()
	p.Title = "排行榜"
	p.TitleLang = "string_rank"
	r := stubI18n("string_rank")
	out := render(t, p, r)
	if !strings.Contains(out, `<span data-lang="string_rank">排行榜</span>`) {
		t.Fatalf("title data-lang missing:\n%s", out)
	}
}

func testRenderNoTotal(t *testing.T) {
	p := DefaultProps()
	p.Title = "排行榜"
	p.Total = "" // defined-but-empty == undefined (both suppress <small>)
	out := render(t, p, nil)
	if strings.Contains(out, "<small>") {
		t.Fatalf("empty total must not emit <small>:\n%s", out)
	}
}

func testRenderUnknownI18n(t *testing.T) {
	p := DefaultProps()
	p.Title = "自定义标题"
	p.TitleLang = "string_unknown"
	p.Total = "3"
	r := stubI18n("string_rank")
	out := render(t, p, r)
	if strings.Contains(out, " data-lang=") {
		t.Fatalf("unknown i18n key must not attach data-lang:\n%s", out)
	}
	// the counter still renders; unit_lang default is not in the known set.
	if !strings.Contains(out, `<small>3 <span>条</span></small>`) {
		t.Fatalf("counter should still render without unit data-lang:\n%s", out)
	}
}

func testRenderNilResolver(t *testing.T) {
	p := DefaultProps()
	p.Title = "排行榜"
	p.TitleLang = "string_rank"
	p.Total = "3"
	out := render(t, p, nil)
	if strings.Contains(out, " data-lang=") {
		t.Fatalf("nil resolver must not attach data-lang:\n%s", out)
	}
}

func testRenderEmptyLang(t *testing.T) {
	p := DefaultProps()
	p.Title = "排行榜"
	p.TitleLang = "" // empty title_lang → no data-lang even with a resolver
	out := render(t, p, stubI18n("string_rank"))
	if strings.Contains(out, " data-lang=") {
		t.Fatalf("empty title_lang must not attach data-lang:\n%s", out)
	}
}

func testRenderEscapes(t *testing.T) {
	p := Props{
		Title: `<script>alert(1)</script>`,
		Unit:  `<b>条</b>`,
		Total: `<img src=x onerror=alert(2)>`,
	}
	out := render(t, p, nil)
	for _, forbidden := range []string{"<script>", "<b>", "<img src=x"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("raw markup %q must be escaped:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("title must be HTML-escaped:\n%s", out)
	}
}

func testRenderEscapesAttributes(t *testing.T) {
	p := DefaultProps()
	p.Title = "排行榜"
	p.TitleLang = `x" onfocus="alert(1)`
	p.Total = "1"
	r := stubI18n(`x" onfocus="alert(1)`)
	out := render(t, p, r)
	if strings.Contains(out, `onfocus="`) {
		t.Fatalf("attribute injection must be escaped:\n%s", out)
	}
}

func testRenderDeterministic(t *testing.T) {
	p := Props{Title: "排行榜", TitleLang: "string_rank", Unit: "条", UnitLang: "string_gbook_t", Total: "7"}
	r := stubI18n("string_rank", "string_gbook_t")
	first := render(t, p, r)
	for i := 0; i < 3; i++ {
		if got := render(t, p, r); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func testRenderNoArtifacts(t *testing.T) {
	out := render(t, Props{Title: "排行榜", Total: "1"}, stubI18n("string_rank"))
	for _, forbidden := range []string{"{%", "{{", "<?", "<?php", "mac_i18n_key(", "|default", "props."} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q:\n%s", forbidden, out)
		}
	}
}
