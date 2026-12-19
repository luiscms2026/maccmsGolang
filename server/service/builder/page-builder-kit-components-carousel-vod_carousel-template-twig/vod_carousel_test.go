package vodcarousel

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, p Props, slides []Slide, cover CoverResolver) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p, slides, cover); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// vodItems are feed rows without a distinct wide image (pic_wide == pic), as
// PageBuilderPbFeed::normalizeList produces when there is no wide/slide image.
func vodItems() []Item {
	return []Item{
		{Name: "影片甲", Pic: "https://cdn.example/a.jpg", PicWide: "https://cdn.example/a.jpg", URL: "/vod/1", TypeID: 1},
		{Name: "影片乙", Pic: "https://cdn.example/b.jpg", PicWide: "https://cdn.example/b.jpg", URL: "/vod/2", TypeID: 2},
		{Name: "影片丙", Pic: "https://cdn.example/c.jpg", PicWide: "https://cdn.example/c.jpg", URL: "/vod/3", TypeID: 3},
	}
}

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 6 {
		t.Fatalf("Schema() has %d props, want 6", len(s))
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
	level, ok := s["level"]
	if !ok || level.Type != "string" || level.Trait != "level" {
		t.Fatalf("level schema = %+v, want string/level", level)
	}
	fillBy, ok := s["fill_by"]
	if !ok || fillBy.Type != "enum" || fillBy.Trait != "sort" || len(fillBy.Values) != 6 {
		t.Fatalf("fill_by schema = %+v, want enum/sort with 6 values", fillBy)
	}
	// fill_by enum order differs from by: hits first, time last (component.json).
	if fillBy.Values[0] != "hits" || fillBy.Values[5] != "time" {
		t.Fatalf("fill_by order = %v, want [hits ... time]", fillBy.Values)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "vod_carousel" {
		t.Fatalf("ID = %q, want vod_carousel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_vod_carousel" {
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
	if len(m.Props) != 6 {
		t.Fatalf("meta props = %d, want 6", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	want := Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "hits_month"}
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
		{"art valid", Props{Bind: "art", Type: 3, Num: 12, By: "score", Level: "9", FillBy: "hits_week"}, true},
		{"custom level", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "7", FillBy: "hits_month"}, true},
		{"unknown bind", Props{Bind: "foo", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "hits_month"}, false},
		{"num below min", Props{Bind: "vod", Type: 0, Num: 0, By: "hits_month", Level: "9", FillBy: "hits_month"}, false},
		{"num above max", Props{Bind: "vod", Type: 0, Num: 13, By: "hits_month", Level: "9", FillBy: "hits_month"}, false},
		{"unknown by", Props{Bind: "vod", Type: 0, Num: 6, By: "bogus", Level: "9", FillBy: "hits_month"}, false},
		{"unknown fill_by", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "bogus"}, false},
		{"negative type", Props{Bind: "vod", Type: -1, Num: 6, By: "hits_month", Level: "9", FillBy: "hits_month"}, false},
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
		{"unknown bind falls back to vod", Props{Bind: "foo", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "hits_month"}, d},
		{"unknown by falls back to hits_month", Props{Bind: "vod", Type: 0, Num: 6, By: "bogus", Level: "9", FillBy: "hits_month"}, d},
		{"num zero uses default 6", Props{Bind: "vod", Type: 0, Num: 0, By: "hits_month", Level: "9", FillBy: "hits_month"}, d},
		{"num negative raised to 1", Props{Bind: "vod", Type: 0, Num: -3, By: "hits_month", Level: "9", FillBy: "hits_month"}, Props{Bind: "vod", Type: 0, Num: 1, By: "hits_month", Level: "9", FillBy: "hits_month"}},
		{"num above max not clamped at render", Props{Bind: "vod", Type: 0, Num: 20, By: "hits_month", Level: "9", FillBy: "hits_month"}, Props{Bind: "vod", Type: 0, Num: 20, By: "hits_month", Level: "9", FillBy: "hits_month"}},
		{"level empty falls back to 9", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "", FillBy: "hits_month"}, d},
		{"fill_by empty follows by", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_week", Level: "9", FillBy: ""}, Props{Bind: "vod", Type: 0, Num: 6, By: "hits_week", Level: "9", FillBy: "hits_week"}},
		{"fill_by hits collapses to hits_month", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "hits"}, d},
		{"fill_by time collapses to hits_month", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "time"}, d},
		{"fill_by unknown falls back to hits_month", Props{Bind: "vod", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "bogus"}, d},
		{"whitespace trim", Props{Bind: " manga ", Type: 0, Num: 6, By: " hits_month ", Level: "9", FillBy: " hits_day "}, Props{Bind: "manga", Type: 0, Num: 6, By: "hits_month", Level: "9", FillBy: "hits_day"}},
		{"valid values preserved", Props{Bind: "art", Type: 7, Num: 8, By: "time", Level: "5", FillBy: "score"}, Props{Bind: "art", Type: 7, Num: 8, By: "time", Level: "5", FillBy: "score"}},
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

func TestPlan(t *testing.T) {
	// Default: primary with level "9", fill by fill_by (hits_month).
	plan := DefaultProps().Plan()
	if plan.Primary != (FeedQuery{Bind: "vod", Num: 6, By: "hits_month", Type: 0, Level: "9"}) {
		t.Fatalf("Primary = %+v", plan.Primary)
	}
	if plan.Fill == nil || *plan.Fill != (FeedQuery{Bind: "vod", Num: 6, By: "hits_month", Type: 0}) {
		t.Fatalf("Fill = %+v", plan.Fill)
	}

	// Custom bind/type/num/by/fill_by are carried through.
	plan = (Props{Bind: "art", Type: 4, Num: 8, By: "time", Level: "5", FillBy: "score"}).Plan()
	if plan.Primary != (FeedQuery{Bind: "art", Num: 8, By: "time", Type: 4, Level: "5"}) {
		t.Fatalf("Primary = %+v", plan.Primary)
	}
	if plan.Fill == nil || *plan.Fill != (FeedQuery{Bind: "art", Num: 8, By: "score", Type: 4}) {
		t.Fatalf("Fill = %+v", plan.Fill)
	}

	// fill_by=hits collapses to hits_month in the fill query.
	plan = (Props{Bind: "vod", Type: 0, Num: 6, By: "hits", Level: "9", FillBy: "hits"}).Plan()
	if plan.Fill == nil || plan.Fill.By != "hits_month" {
		t.Fatalf("Fill.By = %+v, want hits_month", plan.Fill)
	}
}

func TestMergeFill(t *testing.T) {
	primary := []Item{
		{Name: "甲", URL: "/vod/1"},
		{Name: "乙", URL: "/vod/2"},
	}
	fill := []Item{
		{Name: "乙重复", URL: "/vod/2"}, // duplicate URL: skipped
		{Name: "空URL", URL: ""},      // empty URL: skipped
		{Name: "丙", URL: "/vod/3"},   // new
		{Name: "丁", URL: "/vod/4"},   // new
	}

	got := MergeFill(primary, fill, 6)
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4", len(got))
	}
	if got[2].Name != "丙" || got[3].Name != "丁" {
		t.Fatalf("merged = %+v", got)
	}

	// num limit stops the fill early.
	got = MergeFill(primary, fill, 3)
	if len(got) != 3 || got[2].Name != "丙" {
		t.Fatalf("num-limited = %+v", got)
	}

	// No fill: primary returned verbatim (as a new slice).
	got = MergeFill(primary, nil, 6)
	if len(got) != 2 || got[0].Name != "甲" {
		t.Fatalf("no-fill = %+v", got)
	}

	// num <= 0: nothing beyond the primary can be added.
	got = MergeFill(primary, fill, 0)
	if len(got) != 2 {
		t.Fatalf("num 0 = %+v, want primary only", got)
	}
}

func TestRenderWithItems(t *testing.T) {
	out := render(t, DefaultProps(), ItemSlides(vodItems()), nil)

	for _, want := range []string{
		`<div class="bili-feed__carousel pb-cf__carousel"`,
		`data-pb-vc-root`,
		`class="bili-feed__slide is-on"`,
		`data-cover-auto="full"`,
		`fetchpriority="high"`,
		`data-i="0"`, `data-i="1"`, `data-i="2"`,
		`class="bili-feed__dot is-on"`,
		`aria-label="第1张"`, `aria-label="第2张"`, `aria-label="第3张"`,
		`data-dir="-1"`, `data-dir="1"`,
		`data-aria-label="pb_dot_slide"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, `<a class="bili-feed__slide`); got != 3 {
		t.Errorf("slide count = %d, want 3", got)
	}
	if got := strings.Count(out, `<button type="button" class="bili-feed__dot`); got != 3 {
		t.Errorf("dot count = %d, want 3", got)
	}
	// vod: no data-cover-kind, and (without cover data) no vertical orient.
	if strings.Contains(out, "data-cover-kind") {
		t.Errorf("vod bind must not emit data-cover-kind:\n%s", out)
	}
	if strings.Contains(out, "data-cover-orient") {
		t.Errorf("vod without cover resolver must not emit data-cover-orient:\n%s", out)
	}
	// dot lang vars JSON carries the 1-based slide number.
	if !strings.Contains(out, `data-lang-vars='{"n": 1}'`) {
		t.Errorf("dot lang vars missing n=1:\n%s", out)
	}
}

func TestRenderArtBind(t *testing.T) {
	items := vodItems()
	items[0].PicWide = items[0].Pic // no wide image (art rows always have pic_wide == pic)
	out := render(t, Props{Bind: "art", Type: 0, Num: 3, By: "hits_month", Level: "9", FillBy: "hits_month"}, ItemSlides(items), nil)
	if !strings.Contains(out, `data-cover-kind="book"`) {
		t.Errorf("art bind must emit data-cover-kind=book:\n%s", out)
	}
	if got := strings.Count(out, `data-cover-orient="v"`); got != 3 {
		t.Errorf("art orient count = %d, want 3:\n%s", got, out)
	}
}

func TestRenderMangaBind(t *testing.T) {
	out := render(t, Props{Bind: "manga", Type: 0, Num: 3, By: "hits_month", Level: "9", FillBy: "hits_month"}, ItemSlides(vodItems()), nil)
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
	out := render(t, DefaultProps(), ItemSlides(vodItems()), cover)
	if got := strings.Count(out, `data-cover-orient="v"`); got != 1 {
		t.Errorf("vod vertical orient count = %d, want 1:\n%s", got, out)
	}
	// Only the item with TypeID == 2 (影片乙, data-i="1") carries the vertical orient.
	if !strings.Contains(out, `data-i="1" data-cover-auto="full" data-cover-orient="v"`) {
		t.Errorf("second slide must carry the vertical orient:\n%s", out)
	}
}

func TestRenderWidePicSuppressesOrient(t *testing.T) {
	// A distinct wide image (pic_wide != pic) suppresses orient detection and is
	// used as the display src.
	items := []Item{
		{Name: "宽图影片", Pic: "https://cdn.example/poster.jpg", PicWide: "https://cdn.example/wide.jpg", URL: "/vod/9", TypeID: 9},
	}
	out := render(t, Props{Bind: "manga", Type: 0, Num: 1, By: "hits_month", Level: "9", FillBy: "hits_month"}, ItemSlides(items), nil)
	if strings.Contains(out, "data-cover-orient") {
		t.Errorf("distinct wide image must suppress orient:\n%s", out)
	}
	if !strings.Contains(out, `src="https://cdn.example/wide.jpg"`) {
		t.Errorf("wide image must be the display src:\n%s", out)
	}
}

func TestRenderAdSlide(t *testing.T) {
	slides := []Slide{
		SlideFromAd(Ad{URL: "https://ad.example/1", Note: "合成广告", PicHTML: `<img class="ad-img" src="https://ad.example/p.jpg" alt="ad">`}),
		SlideFromItem(vodItems()[0]),
	}
	out := render(t, DefaultProps(), slides, nil)

	for _, want := range []string{
		`class="bili-feed__slide bili-feed__slide--ad is-on"`,
		`href="https://ad.example/1"`,
		`target="_blank" rel="nofollow noopener"`,
		`title="合成广告"`,
		`<img class="ad-img" src="https://ad.example/p.jpg" alt="ad">`,
		`class="bili-feed__ad-badge"`,
		`合成广告`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("ad slide missing %q:\n%s", want, out)
		}
	}
	// A note-carrying ad must NOT emit the fallback data-title marker.
	if strings.Contains(out, `data-title="ui_d7ed40ba4a"`) {
		t.Errorf("ad with note must not emit fallback data-title:\n%s", out)
	}
}

func TestRenderAdSlideNoNote(t *testing.T) {
	slides := []Slide{
		SlideFromAd(Ad{URL: "https://ad.example/2", Note: ""}),
		SlideFromItem(vodItems()[0]),
	}
	out := render(t, DefaultProps(), slides, nil)
	if !strings.Contains(out, `title="轮播广告"`) {
		t.Errorf("ad without note must title 轮播广告:\n%s", out)
	}
	if !strings.Contains(out, `data-title="ui_d7ed40ba4a"`) {
		t.Errorf("ad without note must emit fallback data-title:\n%s", out)
	}
	if !strings.Contains(out, `<span data-lang="ui_d7ed40ba4a">轮播广告</span>`) {
		t.Errorf("ad without note must render localized fallback caption:\n%s", out)
	}
}

func TestRenderAdOnlyRendersNothing(t *testing.T) {
	// The v11 guard is `items is not empty`: ad-only slide lists render nothing.
	out := render(t, DefaultProps(), []Slide{SlideFromAd(Ad{URL: "https://ad.example/3"})}, nil)
	if out != "" {
		t.Fatalf("ad-only slides must render nothing, got %q", out)
	}
}

func TestRenderEmptyItems(t *testing.T) {
	if out := render(t, DefaultProps(), nil, nil); out != "" {
		t.Fatalf("empty slides must render nothing, got %q", out)
	}
}

func TestRenderEscapesXSS(t *testing.T) {
	items := []Item{
		{Name: `<script>alert('x')</script>`, Pic: "https://cdn.example/a.jpg", PicWide: "https://cdn.example/a.jpg", URL: "javascript:alert(1)", TypeID: 1},
	}
	out := render(t, DefaultProps(), ItemSlides(items), nil)
	if strings.Contains(out, "<script>") {
		t.Errorf("name not escaped, raw <script> present:\n%s", out)
	}
	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: URL not neutralized:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("name not HTML-escaped:\n%s", out)
	}
}
