package mangamosaichero

import (
	"fmt"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("normalize_positive_applies_defaults", testNormalizePositive)
	t.Run("normalize_negative_rejects_bad_props", testNormalizeNegative)
	t.Run("render_positive_full_group_markup", testRenderPositiveFullGroup)
	t.Run("render_positive_multiple_groups_nav_dots", testRenderMultipleGroups)
	t.Run("render_positive_blurb_truncation", testRenderBlurbTruncation)
	t.Run("render_negative_empty_feed_renders_nothing", testRenderEmpty)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("fault_invalid_props_error_not_panic", testFaultInvalidProps)
}

func mosaicItems(n int) []Item {
	items := make([]Item, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, Item{
			Name:  fmt.Sprintf("作品%d", i),
			URL:   fmt.Sprintf("/manga/%d", i),
			Pic:   fmt.Sprintf("/img/%d.jpg", i),
			Class: "热血,冒险",
			Blurb: fmt.Sprintf("第%d部作品简介", i),
		})
	}
	return items
}

func testSchema(t *testing.T) {
	s := PropsSchema()
	if len(s) != 4 {
		t.Fatalf("PropsSchema: got %d entries, want 4", len(s))
	}
	byName := map[string]PropSpec{}
	for _, p := range s {
		byName[p.Name] = p
	}

	bind := byName["bind"]
	if bind.Type != "enum" || len(bind.Values) != 3 || bind.Values[0] != "vod" || bind.Values[1] != "manga" || bind.Values[2] != "art" {
		t.Errorf("bind schema mismatch: %+v", bind)
	}
	if bind.Default != "manga" {
		t.Errorf("bind default = %v, want manga", bind.Default)
	}

	num := byName["num"]
	if num.Type != "number" || num.Min != 1 || num.Max != 50 {
		t.Errorf("num schema mismatch: %+v", num)
	}
	if num.Default != 24 {
		t.Errorf("num default = %v, want 24", num.Default)
	}

	by := byName["by"]
	if len(by.Values) != 6 || by.Values[5] != "score" {
		t.Errorf("by values mismatch: %+v", by.Values)
	}
	if by.Default != "hits_week" {
		t.Errorf("by default = %v, want hits_week", by.Default)
	}

	if byName["type"].Mid != 12 || byName["type"].Default != 0 {
		t.Errorf("type schema mismatch: %+v", byName["type"])
	}
	if ComponentID != "manga_mosaic_hero" || Category != "carousel" || Kind != "carousel" {
		t.Errorf("component identity mismatch: %q %q %q", ComponentID, Category, Kind)
	}
}

func testNormalizePositive(t *testing.T) {
	p, err := Normalize(DefaultProps())
	if err != nil {
		t.Fatalf("Normalize(defaults): %v", err)
	}
	if p.Bind != "manga" || p.Type != 0 || p.Num != 24 || p.By != "hits_week" {
		t.Errorf("defaults not applied: %+v", p)
	}

	// Partial override: only set what the designer changed; the rest default.
	p, err = Normalize(Props{Bind: "vod", Num: 6})
	if err != nil {
		t.Fatalf("Normalize(vod/6): %v", err)
	}
	if p.Bind != "vod" || p.Num != 6 || p.Type != 0 || p.By != "hits_week" {
		t.Errorf("partial override not merged with defaults: %+v", p)
	}

	// num=0 means "unset" and falls back to the default (Twig |default chain).
	p, err = Normalize(Props{Num: 0})
	if err != nil {
		t.Fatalf("Normalize(num=0): %v", err)
	}
	if p.Num != 24 {
		t.Errorf("num=0 must fall back to 24, got %d", p.Num)
	}
}

func testNormalizeNegative(t *testing.T) {
	cases := []Props{
		{Bind: "music"},   // unknown bind
		{By: "downloads"}, // unknown sort
		{Num: -1},         // below min
		{Num: 51},         // above max
		{Type: -1},        // negative category
	}
	for _, c := range cases {
		if _, err := Normalize(c); err == nil {
			t.Errorf("Normalize(%+v): expected error, got nil", c)
		}
	}
}

func testRenderPositiveFullGroup(t *testing.T) {
	html, err := Render(DefaultProps(), mosaicItems(6))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)

	for _, want := range []string{
		`data-component="manga_mosaic_hero"`,
		`data-mc-mosaic`,
		`aria-label="推荐拼贴"`,
		`data-lang-aria-label="carousel_collage_aria"`,
		`class="mc-mosaic__group is-focus" data-group="0"`,
		`mc-mosaic__card--tall`,
		`mc-mosaic__card--md`,
		`mc-mosaic__card--sm`,
		`data-i="0"`,
		`data-i="5"`,
		`mc-mosaic__shade`,
		`mc-mosaic__meta`,
		`mc-mosaic__thumb`,
		`mc-mosaic__meta-body`,
		`<strong>作品0</strong>`,
		`class="mc-mosaic__tag">热血</span>`,
		`<em>第0部作品简介</em>`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("render missing %q\noutput:\n%s", want, s)
		}
	}
	// Six items is exactly one group: no nav/dots chrome.
	if strings.Contains(s, "mc-mosaic__nav") || strings.Contains(s, "mc-mosaic__dots") {
		t.Errorf("6 items must not render nav/dots:\n%s", s)
	}
	// Only the tall card (pi==0) carries the meta block; sm/md cards must not.
	if strings.Contains(s, `>作品1</strong>`) {
		t.Errorf("sm card must not render a <strong> meta body:\n%s", s)
	}
}

func testRenderMultipleGroups(t *testing.T) {
	html, err := Render(DefaultProps(), mosaicItems(7))
	if err != nil {
		t.Fatalf("Render(7 items): %v", err)
	}
	s := string(html)

	for _, want := range []string{
		`data-group="0"`,
		`data-group="1"`,
		`mc-mosaic__nav--prev`,
		`mc-mosaic__nav--next`,
		`data-dir="-1"`,
		`data-dir="1"`,
		`class="mc-mosaic__dot is-on" data-i="0"`,
		`data-i="6"`,
		`aria-label="第1组"`,
		`aria-label="第7组"`, // v11 loop.index is 1-based (7th item, not 2nd group)
		`data-lang-vars='{"n": 7}'`,
		`data-aria-label="pb_dot_group"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("render(7 items) missing %q\noutput:\n%s", want, s)
		}
	}
	// Exactly two dot buttons (group starts at i=0 and i=6). The container
	// class "mc-mosaic__dots" must not be counted, so match the full attribute.
	buttons := strings.Count(s, `class="mc-mosaic__dot"`) + strings.Count(s, `class="mc-mosaic__dot is-on"`)
	if buttons != 2 {
		t.Errorf("dot button count = %d, want 2\noutput:\n%s", buttons, s)
	}
}

func testRenderBlurbTruncation(t *testing.T) {
	long := strings.Repeat("长", 40)
	items := []Item{{Name: "作品", URL: "/manga/1", Pic: "/i.jpg", Blurb: long}}
	html, err := Render(DefaultProps(), items)
	if err != nil {
		t.Fatalf("Render(truncation): %v", err)
	}
	s := string(html)
	if !strings.Contains(s, "…") {
		t.Errorf("40-rune blurb must be truncated with ellipsis:\n%s", s)
	}
	if strings.Contains(s, strings.Repeat("长", 37)) {
		t.Errorf("blurb not truncated to 36 runes:\n%s", s)
	}
	// 36 runes exactly, followed by the ellipsis.
	if !strings.Contains(s, strings.Repeat("长", 36)+"…") {
		t.Errorf("expected exactly 36 runes + ellipsis:\n%s", s)
	}
}

func testRenderEmpty(t *testing.T) {
	html, err := Render(DefaultProps(), nil)
	if err != nil {
		t.Fatalf("Render(empty): %v", err)
	}
	if html != "" {
		t.Errorf("empty feed must render nothing, got %q", string(html))
	}
}

func testRenderEscape(t *testing.T) {
	items := []Item{{
		Name:  `<script>alert("x")</script>`,
		URL:   "javascript:alert(1)",
		Pic:   "/img/x.jpg",
		Class: `<b>tag</b>`,
		Blurb: `<img src=x onerror=alert(1)>危险内容`,
	}}
	html, err := Render(DefaultProps(), items)
	if err != nil {
		t.Fatalf("Render(escape): %v", err)
	}
	s := string(html)

	if strings.Contains(s, "<script>alert") {
		t.Errorf("name not escaped:\n%s", s)
	}
	if strings.Contains(s, "javascript:alert") {
		t.Errorf("javascript: URL not neutralized in href:\n%s", s)
	}
	// This component does NOT strip blurb tags (unlike a stripTags helper): it
	// relies on html/template escaping, so the raw tag must never appear but
	// the escaped form does.
	if strings.Contains(s, "<img src=x") {
		t.Errorf("blurb raw <img> leaked:\n%s", s)
	}
	if !strings.Contains(s, "&lt;img") {
		t.Errorf("blurb <img> should be escaped as text:\n%s", s)
	}
	if strings.Contains(s, "<b>tag</b>") {
		t.Errorf("class tag not escaped:\n%s", s)
	}
	if !strings.Contains(s, "&lt;b&gt;tag&lt;/b&gt;") {
		t.Errorf("class tag should render escaped as text:\n%s", s)
	}
	if !strings.Contains(s, "&lt;script&gt;") {
		t.Errorf("expected escaped script tag in name output:\n%s", s)
	}
	if !strings.Contains(s, "危险内容") {
		t.Errorf("blurb text lost after escaping:\n%s", s)
	}
}

func testFaultInvalidProps(t *testing.T) {
	items := []Item{{Name: "x", URL: "/manga/1", Pic: "/i.jpg"}}
	if _, err := Render(Props{Bind: "bogus"}, items); err == nil {
		t.Fatal("Render with invalid bind must error")
	}
	if _, err := Render(Props{Num: 999}, items); err == nil {
		t.Fatal("Render with num out of range must error")
	}
}
