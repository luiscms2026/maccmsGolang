package novelhomebanner

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, p Props, items []Item) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p, items); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// items returns a small synthetic feed list (already mac_url_img-resolved).
func items() []Item {
	return []Item{
		{Name: "作品甲", Pic: "https://cdn.example/a.jpg", URL: "/art/1", Blurb: "甲简介"},
		{Name: "作品乙", Pic: "https://cdn.example/b.jpg", URL: "/art/2", Blurb: "乙简介"},
		{Name: "作品丙", Pic: "https://cdn.example/c.jpg", URL: "/art/3", Blurb: ""},
	}
}

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("Schema() has %d props, want 4", len(s))
	}
	bind, ok := s["bind"]
	if !ok || bind.Type != "enum" || bind.Trait != "bind" {
		t.Fatalf("bind schema = %+v, want enum/bind", bind)
	}
	if len(bind.Values) != 3 || bind.Values[0] != "vod" || bind.Values[2] != "art" {
		t.Fatalf("bind values = %v, want [vod manga art]", bind.Values)
	}
	typ, ok := s["type"]
	if !ok || typ.Type != "category" || typ.Trait != "category" || typ.Mid != 2 {
		t.Fatalf("type schema = %+v, want category/mid 2/category", typ)
	}
	num, ok := s["num"]
	if !ok || num.Type != "number" || num.Trait != "count" {
		t.Fatalf("num schema = %+v, want number/count", num)
	}
	if num.Min == nil || *num.Min != 1 || num.Max == nil || *num.Max != 12 {
		t.Fatalf("num bounds = min %v max %v, want 1/12", num.Min, num.Max)
	}
	by, ok := s["by"]
	if !ok || by.Type != "enum" || by.Trait != "sort" || len(by.Values) != 6 {
		t.Fatalf("by schema = %+v, want enum/sort with 6 values", by)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "novel_home_banner" {
		t.Fatalf("ID = %q, want novel_home_banner", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_novel_home_banner" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "carousel" || m.Kind != "carousel" || m.StyleMode != "component" {
		t.Fatalf("category/kind/styleMode = %q/%q/%q", m.Category, m.Kind, m.StyleMode)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PageTypes) != 3 || m.PageTypes[0] != "home" {
		t.Fatalf("pageTypes = %v, want [home list detail]", m.PageTypes)
	}
	if len(m.Props) != 4 {
		t.Fatalf("meta props = %d, want 4", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	// The bind default is "art" (unlike most carousels), by default "hits_week".
	want := Props{Bind: "art", Type: 0, Num: 6, By: "hits_week"}
	if p != want {
		t.Fatalf("DefaultProps() = %+v, want %+v", p, want)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps() invalid: %v", err)
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		p    Props
		want bool // true = valid
	}{
		{"default valid", DefaultProps(), true},
		{"vod valid", Props{Bind: "vod", Type: 1, Num: 12, By: "score"}, true},
		{"manga valid", Props{Bind: "manga", Type: 0, Num: 1, By: "time"}, true},
		{"art valid", Props{Bind: "art", Type: 3, Num: 6, By: "hits_week"}, true},
		{"unknown bind", Props{Bind: "foo", Type: 0, Num: 6, By: "hits_week"}, false},
		{"num below min", Props{Bind: "art", Type: 0, Num: 0, By: "hits_week"}, false},
		{"num above max", Props{Bind: "art", Type: 0, Num: 13, By: "hits_week"}, false},
		{"unknown by", Props{Bind: "art", Type: 0, Num: 6, By: "bogus"}, false},
		{"negative type", Props{Bind: "art", Type: -1, Num: 6, By: "hits_week"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.p.Validate()
			if c.want && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !c.want && err == nil {
				t.Fatalf("Validate() = nil, want error for %+v", c.p)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	d := DefaultProps()
	cases := []struct {
		name string
		in   Props
		want Props
	}{
		{"empty falls back to defaults", Props{}, d},
		{"unknown bind falls back to art", Props{Bind: "foo", Type: 0, Num: 6, By: "hits_week"}, d},
		{"unknown by falls back to hits_week", Props{Bind: "art", Type: 0, Num: 6, By: "bogus"}, d},
		{"num zero uses default 6", Props{Bind: "art", Type: 0, Num: 0, By: "hits_week"}, d},
		{"num negative raised to 1", Props{Bind: "art", Type: 0, Num: -3, By: "hits_week"}, Props{Bind: "art", Type: 0, Num: 1, By: "hits_week"}},
		{"num above max not clamped at render", Props{Bind: "art", Type: 0, Num: 20, By: "hits_week"}, Props{Bind: "art", Type: 0, Num: 20, By: "hits_week"}},
		{"whitespace trim", Props{Bind: " manga ", Type: 0, Num: 6, By: " hits_week "}, Props{Bind: "manga", Type: 0, Num: 6, By: "hits_week"}},
		{"valid values preserved", Props{Bind: "vod", Type: 7, Num: 8, By: "time"}, Props{Bind: "vod", Type: 7, Num: 8, By: "time"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.in.Normalize()
			if got != c.want {
				t.Fatalf("Normalize() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestQuery(t *testing.T) {
	q := DefaultProps().Query()
	want := FeedQuery{Bind: "art", Num: 6, By: "hits_week", Type: 0}
	if q != want {
		t.Fatalf("Query() = %+v, want %+v", q, want)
	}
	q = (Props{Bind: "vod", Type: 4, Num: 8, By: "score"}).Query()
	if q != (FeedQuery{Bind: "vod", Num: 8, By: "score", Type: 4}) {
		t.Fatalf("Query() = %+v", q)
	}
}

func TestRenderWithItems(t *testing.T) {
	out := render(t, DefaultProps(), items())

	for _, want := range []string{
		`<section class="nv-banner" data-component="novel_home_banner" data-nv-banner`,
		`aria-label="编辑推荐"`,
		`data-lang-aria-label="novel_banner_editor_pick_aria"`,
		`class="nv-banner__btn nv-banner__btn--prev"`,
		`data-dir="-1"`,
		`aria-label="向左"`,
		`data-lang-aria-label="carousel_prev_aria"`,
		`class="nv-banner__btn nv-banner__btn--next"`,
		`data-dir="1"`,
		`aria-label="向右"`,
		`data-lang-aria-label="carousel_next_aria"`,
		`<div class="nv-banner__viewport">`,
		`<div class="nv-banner__track">`,
		`<a class="nv-banner__slide" href="/art/1">`,
		`<span class="nv-banner__cover">`,
		`<img data-cover src="https://cdn.example/a.jpg" alt="作品甲" width="120" height="160" loading="lazy" decoding="async">`,
		`<span class="nv-banner__body">`,
		`<strong>作品甲</strong>`,
		`<span class="nv-banner__cta" data-lang="manga_spot_read">立即阅读</span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Three slides, each with the art CTA (bind default art).
	if got := strings.Count(out, `<a class="nv-banner__slide"`); got != 3 {
		t.Errorf("slide count = %d, want 3", got)
	}
	if got := strings.Count(out, `<span class="nv-banner__cta"`); got != 3 {
		t.Errorf("cta count = %d, want 3", got)
	}
}

func TestRenderSingleItemNoNav(t *testing.T) {
	out := render(t, DefaultProps(), items()[:1])
	if strings.Contains(out, "nv-banner__btn--prev") || strings.Contains(out, "nv-banner__btn--next") {
		t.Errorf("single item must not render nav buttons:\n%s", out)
	}
	if !strings.Contains(out, `<section class="nv-banner"`) {
		t.Errorf("single item must still render the section:\n%s", out)
	}
}

func TestRenderEmptyItems(t *testing.T) {
	if out := render(t, DefaultProps(), nil); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func TestRenderBlurbTruncation(t *testing.T) {
	long := strings.Repeat("字", 50) // 50 runes
	it := []Item{
		{Name: "长简介", Pic: "https://cdn.example/a.jpg", URL: "/art/1", Blurb: long},
		{Name: "短简介", Pic: "https://cdn.example/b.jpg", URL: "/art/2", Blurb: "一句话简介"},
	}
	out := render(t, DefaultProps(), it)

	// Long blurb: first 42 runes plus the ellipsis, no more.
	truncated := strings.Repeat("字", 42) + "…"
	if !strings.Contains(out, truncated) {
		t.Errorf("long blurb not truncated to 42 runes + ellipsis:\n%s", out)
	}
	if strings.Contains(out, strings.Repeat("字", 43)) {
		t.Errorf("long blurb leaked beyond 42 runes:\n%s", out)
	}
	// Short blurb: rendered verbatim, no ellipsis after it.
	if !strings.Contains(out, "<em>一句话简介</em>") {
		t.Errorf("short blurb not rendered verbatim:\n%s", out)
	}
}

func TestRenderNoBlurbFallback(t *testing.T) {
	out := render(t, DefaultProps(), items()) // items()[2] has empty blurb
	if !strings.Contains(out, `<span data-lang="carousel_pick_aria">精选推荐</span>`) {
		t.Errorf("empty blurb must render the 精选推荐 fallback:\n%s", out)
	}
}

func TestRenderCtaPerBind(t *testing.T) {
	cases := []struct {
		bind string
		cta  string
		lang string
	}{
		{"art", "立即阅读", "manga_spot_read"},
		{"manga", "开始阅读", "manga_read_now"},
		{"vod", "立即观看", "novel_banner_cta_watch"},
	}
	for _, c := range cases {
		t.Run(c.bind, func(t *testing.T) {
			p := DefaultProps()
			p.Bind = c.bind
			out := render(t, p, items()[:1])
			want := `<span class="nv-banner__cta" data-lang="` + c.lang + `">` + c.cta + `</span>`
			if !strings.Contains(out, want) {
				t.Fatalf("bind %q: output missing %q:\n%s", c.bind, want, out)
			}
		})
	}
}

func TestRenderEscapesXSS(t *testing.T) {
	it := []Item{
		{Name: `<script>alert('x')</script>`, Pic: "https://cdn.example/a.jpg", URL: "javascript:alert(1)", Blurb: "<b>粗</b>"},
	}
	out := render(t, DefaultProps(), it)
	if strings.Contains(out, "<script>") {
		t.Errorf("name not escaped, raw <script> present:\n%s", out)
	}
	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: URL not neutralized:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("name not HTML-escaped:\n%s", out)
	}
	// The blurb is treated as plain text (already stripped upstream); a raw tag
	// must be escaped, never rendered as markup.
	if strings.Contains(out, "<b>") {
		t.Errorf("blurb rendered as markup instead of escaped text:\n%s", out)
	}
}
