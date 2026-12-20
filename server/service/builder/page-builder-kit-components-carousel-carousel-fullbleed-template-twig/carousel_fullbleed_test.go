package carouselfullbleed

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, p Props, items []Item, cover CoverResolver) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p, items, cover); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// vodItems returns three vod slides with no distinct wide image (PicWide == Pic),
// so the orientation logic applies.
func vodItems() []Item {
	return []Item{
		{Name: "影片甲", Pic: "https://cdn.example/a.jpg", PicWide: "https://cdn.example/a.jpg", URL: "/vod/1", TypeID: 1, Blurb: "甲简介"},
		{Name: "影片乙", Pic: "https://cdn.example/b.jpg", PicWide: "https://cdn.example/b.jpg", URL: "/vod/2", TypeID: 2, Blurb: "乙简介"},
		{Name: "影片丙", Pic: "https://cdn.example/c.jpg", PicWide: "https://cdn.example/c.jpg", URL: "/vod/3", TypeID: 3},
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
	if !ok || typ.Type != "category" || typ.Trait != "category" || typ.Mid != 1 {
		t.Fatalf("type schema = %+v, want category/mid 1/category", typ)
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
	if m.ID != "carousel-fullbleed" {
		t.Fatalf("ID = %q, want carousel-fullbleed", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_comp_carousel_fullbleed" {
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
	if p.Bind != "vod" || p.Type != 0 || p.Num != 6 || p.By != "hits" {
		t.Fatalf("DefaultProps() = %+v, want {vod 0 6 hits}", p)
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
		{"manga valid", Props{Bind: "manga", Type: 3, Num: 12, By: "score"}, true},
		{"unknown bind", Props{Bind: "foo", Type: 0, Num: 6, By: "hits"}, false},
		{"num below min", Props{Bind: "vod", Type: 0, Num: 0, By: "hits"}, false},
		{"num above max", Props{Bind: "vod", Type: 0, Num: 13, By: "hits"}, false},
		{"unknown by", Props{Bind: "vod", Type: 0, Num: 6, By: "bogus"}, false},
		{"negative type", Props{Bind: "vod", Type: -1, Num: 6, By: "hits"}, false},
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
	cases := []struct {
		name string
		in   Props
		want Props
	}{
		{"empty falls back to defaults", Props{}, DefaultProps()},
		{"unknown bind falls back to vod", Props{Bind: "foo", Type: 0, Num: 6, By: "hits"}, DefaultProps()},
		{"unknown by falls back to hits", Props{Bind: "vod", Type: 0, Num: 6, By: "bogus"}, DefaultProps()},
		{"num below min uses default 6", Props{Bind: "vod", Type: 0, Num: 0, By: "hits"}, DefaultProps()},
		{"num above max clamps to 12", Props{Bind: "vod", Type: 0, Num: 100, By: "hits"}, Props{Bind: "vod", Type: 0, Num: 12, By: "hits"}},
		{"negative type raised to 0", Props{Bind: "vod", Type: -1, Num: 6, By: "hits"}, DefaultProps()},
		{"whitespace trim", Props{Bind: " manga ", Type: 0, Num: 6, By: " hits "}, Props{Bind: "manga", Type: 0, Num: 6, By: "hits"}},
		{"valid values preserved", Props{Bind: "art", Type: 7, Num: 3, By: "time"}, Props{Bind: "art", Type: 7, Num: 3, By: "time"}},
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
	if q != (FeedQuery{Bind: "vod", Num: 6, By: "hits", Type: 0}) {
		t.Fatalf("Query() = %+v", q)
	}
	// A custom type is carried through; an out-of-range num is clamped first.
	q = (Props{Bind: "art", Type: 9, Num: 99, By: "time"}).Query()
	if q != (FeedQuery{Bind: "art", Num: 12, By: "time", Type: 9}) {
		t.Fatalf("Query() = %+v", q)
	}
}

func TestRenderWithItems(t *testing.T) {
	out := render(t, DefaultProps(), vodItems(), nil)

	for _, want := range []string{
		`<section class="pb-cfb"`,
		`data-pb-carousel-fullbleed`,
		`data-pb-cfb-root`,
		`class="pb-cfb__slide is-on"`,
		`fetchpriority="high"`,
		`data-i="0"`, `data-i="1"`, `data-i="2"`,
		`class="pb-cfb__dot is-on"`,
		`data-aria-label="pb_dot_slide"`,
		`data-lang-vars='{"n": 1}'`,
		`aria-label="第2张"`,
		`class="pb-cfb__btn" data-dir="-1"`,
		`class="pb-cfb__btn" data-dir="1"`,
		`aria-label="上一张"`,
		`aria-label="下一张"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, `<a class="pb-cfb__slide`); got != 3 {
		t.Errorf("slide count = %d, want 3", got)
	}
	if got := strings.Count(out, `<button type="button" class="pb-cfb__dot`); got != 3 {
		t.Errorf("dot count = %d, want 3", got)
	}
	if got := strings.Count(out, `class="pb-cfb__btn"`); got != 2 {
		t.Errorf("nav btn count = %d, want 2", got)
	}
	// vod: no data-cover-kind, and (without cover data) no vertical orient.
	if strings.Contains(out, "data-cover-kind") {
		t.Errorf("vod bind must not emit data-cover-kind:\n%s", out)
	}
	if strings.Contains(out, "data-cover-orient") {
		t.Errorf("vod without cover resolver must not emit data-cover-orient:\n%s", out)
	}
	// Overlay title/sub.
	if !strings.Contains(out, `<h2 class="pb-cfb__title">影片甲</h2>`) {
		t.Errorf("first slide title missing:\n%s", out)
	}
	if !strings.Contains(out, `<p class="pb-cfb__sub">甲简介</p>`) {
		t.Errorf("first slide blurb missing:\n%s", out)
	}
}

func TestRenderArtBind(t *testing.T) {
	out := render(t, Props{Bind: "art", Type: 0, Num: 3, By: "hits"}, vodItems(), nil)
	if !strings.Contains(out, `data-cover-kind="book"`) {
		t.Errorf("art bind must emit data-cover-kind=book:\n%s", out)
	}
	if got := strings.Count(out, `data-cover-orient="v"`); got != 3 {
		t.Errorf("art orient count = %d, want 3:\n%s", got, out)
	}
}

func TestRenderMangaBind(t *testing.T) {
	out := render(t, Props{Bind: "manga", Type: 0, Num: 3, By: "hits"}, vodItems(), nil)
	if strings.Contains(out, "data-cover-kind") {
		t.Errorf("manga bind must not emit data-cover-kind:\n%s", out)
	}
	if got := strings.Count(out, `data-cover-orient="v"`); got != 3 {
		t.Errorf("manga orient count = %d, want 3:\n%s", got, out)
	}
}

func TestRenderVodVerticalCover(t *testing.T) {
	cover := func(typeID int) *Cover {
		if typeID == 2 {
			return &Cover{Orient: OrientVertical}
		}
		return &Cover{Orient: OrientHorizontal}
	}
	out := render(t, DefaultProps(), vodItems(), cover)
	if got := strings.Count(out, `data-cover-orient="v"`); got != 1 {
		t.Errorf("vod vertical orient count = %d, want 1:\n%s", got, out)
	}
	// Only item with TypeID == 2 (影片乙) carries the vertical orient.
	if !strings.Contains(out, `data-i="1" data-cover-auto="fit" data-cover-orient="v"`) {
		t.Errorf("second slide must carry the vertical orient:\n%s", out)
	}
}

func TestRenderWideImageSkipsOrientAndUsesWide(t *testing.T) {
	items := []Item{
		{Name: "宽图", Pic: "https://cdn.example/poster.jpg", PicWide: "https://cdn.example/wide.jpg", URL: "/vod/1", TypeID: 2},
	}
	cover := func(typeID int) *Cover { return &Cover{Orient: OrientVertical} }
	out := render(t, DefaultProps(), items, cover)
	// A distinct wide image suppresses the vertical orientation...
	if strings.Contains(out, "data-cover-orient") {
		t.Errorf("distinct wide image must not emit data-cover-orient:\n%s", out)
	}
	// ...and the slide image is the wide image, not the poster.
	if !strings.Contains(out, `src="https://cdn.example/wide.jpg"`) {
		t.Errorf("slide img must use pic_wide:\n%s", out)
	}
	if strings.Contains(out, "poster.jpg") {
		t.Errorf("slide img must not fall back to pic when pic_wide is present:\n%s", out)
	}
}

func TestRenderBlurbTruncation(t *testing.T) {
	long := strings.Repeat("字", 85)
	items := []Item{
		{Name: "甲", Pic: "https://cdn.example/a.jpg", PicWide: "https://cdn.example/a.jpg", URL: "/vod/1", TypeID: 1, Blurb: long},
	}
	out := render(t, DefaultProps(), items, nil)
	want := strings.Repeat("字", 80)
	if !strings.Contains(out, want) {
		t.Errorf("blurb must be truncated to 80 runes:\n%s", out)
	}
	if strings.Contains(out, strings.Repeat("字", 81)) {
		t.Errorf("blurb over 80 runes must not appear:\n%s", out)
	}
}

func TestRenderEmptyItems(t *testing.T) {
	if out := render(t, DefaultProps(), nil, nil); out != "" {
		t.Fatalf("empty items must render nothing, got %q", out)
	}
}

func TestRenderEscapesXSS(t *testing.T) {
	items := []Item{
		{Name: `<script>alert('x')</script>`, Pic: "https://cdn.example/a.jpg", PicWide: "https://cdn.example/a.jpg", URL: "javascript:alert(1)", TypeID: 1, Blurb: `<img src=x onerror=alert(1)>`},
	}
	out := render(t, DefaultProps(), items, nil)
	if strings.Contains(out, "<script>") {
		t.Errorf("name not escaped, raw <script> present:\n%s", out)
	}
	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: URL not neutralized:\n%s", out)
	}
	if strings.Contains(out, "<img src=x") {
		t.Errorf("blurb not escaped, raw <img> present:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("name not HTML-escaped:\n%s", out)
	}
}
