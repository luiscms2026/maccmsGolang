package mangahomespotlight

import (
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("normalize_positive_applies_defaults", testNormalizePositive)
	t.Run("normalize_negative_rejects_bad_props", testNormalizeNegative)
	t.Run("render_positive_section_markup", testRenderPositive)
	t.Run("render_positive_no_hero_variant", testRenderNoHero)
	t.Run("render_negative_empty_feed_renders_nothing", testRenderEmpty)
	t.Run("render_negative_escapes_xss_and_strips_tags", testRenderEscape)
	t.Run("render_negative_empty_blurb_falls_back", testRenderNoBlurb)
	t.Run("fault_invalid_props_error_not_panic", testFaultInvalidProps)
}

func testSchema(t *testing.T) {
	s := PropsSchema()
	if len(s) != 7 {
		t.Fatalf("PropsSchema: got %d entries, want 7", len(s))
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
	if num.Type != "number" || num.Min != 1 || num.Max != 12 {
		t.Errorf("num schema mismatch: %+v", num)
	}
	if num.Default != 7 {
		t.Errorf("num default = %v, want 7", num.Default)
	}

	by := byName["by"]
	if len(by.Values) != 6 || by.Values[5] != "score" {
		t.Errorf("by values mismatch: %+v", by.Values)
	}
	if by.Default != "hits_month" {
		t.Errorf("by default = %v, want hits_month", by.Default)
	}

	if byName["type"].Mid != 12 {
		t.Errorf("type mid = %d, want 12", byName["type"].Mid)
	}
	if byName["show_hero"].Default != true {
		t.Errorf("show_hero default = %v, want true", byName["show_hero"].Default)
	}
	if ComponentID != "manga_home_spotlight" || Category != "carousel" || Kind != "carousel" {
		t.Errorf("component identity mismatch: %q %q %q", ComponentID, Category, Kind)
	}
}

func testNormalizePositive(t *testing.T) {
	p, err := Normalize(DefaultProps())
	if err != nil {
		t.Fatalf("Normalize(defaults): %v", err)
	}
	if p.Bind != "manga" || p.Num != 7 || p.By != "hits_month" || p.Title != "为你推荐" || p.Subtitle != "Pick你的最爱！" || !*p.ShowHero {
		t.Errorf("defaults not applied: %+v", p)
	}

	// Partial override: only set what the designer changed; the rest default.
	p, err = Normalize(Props{Bind: "vod", Num: 3})
	if err != nil {
		t.Fatalf("Normalize(vod/3): %v", err)
	}
	if p.Bind != "vod" || p.Num != 3 || p.By != "hits_month" || p.Title != "为你推荐" || !*p.ShowHero {
		t.Errorf("partial override not merged with defaults: %+v", p)
	}
}

func testNormalizeNegative(t *testing.T) {
	cases := []Props{
		{Bind: "music"},   // unknown bind
		{By: "downloads"}, // unknown sort
		{Num: -1},         // below min
		{Num: 13},         // above max
		{Type: -1},        // negative category
	}
	for _, c := range cases {
		if _, err := Normalize(c); err == nil {
			t.Errorf("Normalize(%+v): expected error, got nil", c)
		}
	}
}

func testRenderPositive(t *testing.T) {
	items := []Item{
		{Name: "进击的巨人", URL: "/manga/1", Pic: "/img/1.jpg", Class: "热血,冒险,", Remarks: "悬疑", Blurb: "<p>巨人与人类的战斗。</p>"},
		{Name: "海贼王", URL: "/manga/2", Pic: "/img/2.jpg", Class: "", Remarks: "冒险", Blurb: "路飞的航海。"},
	}
	html, err := Render(DefaultProps(), items)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)

	for _, want := range []string{
		`data-component="manga_home_spotlight"`,
		`data-mc-pick`,
		`aria-labelledby="mc-pick-h"`,
		`>进击的巨人</h3>`,
		`data-spot-name`,
		`<span>热血</span>`,
		`<span>冒险</span>`,
		`class="mc-spot__thumb is-on"`,
		`aria-selected="true"`,
		`data-i="1"`,
		`data-img="/img/2.jpg"`,
		`data-tags="冒险"`,
		`data-spot-img`,
		`>立即阅读</a>`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("render missing %q\noutput:\n%s", want, s)
		}
	}
	// first item's class is "热血,冒险," -> tags 热血/冒险, no remarks tag.
	if strings.Contains(s, "<span>悬疑</span>") {
		t.Errorf("remarks tag should be suppressed when class is present:\n%s", s)
	}
	// cta defaults to 立即阅读 for manga bind.
	if strings.Contains(s, "立即播放") {
		t.Errorf("manga bind must use 立即阅读 CTA:\n%s", s)
	}
}

func testRenderNoHero(t *testing.T) {
	items := []Item{{Name: "海贼王", URL: "/manga/2", Pic: "/img/2.jpg", Blurb: "x"}}
	html, err := Render(Props{Bind: "manga", Num: 7, By: "hits_month", Title: "为你推荐", Subtitle: "Pick你的最爱！", ShowHero: boolPtr(false)}, items)
	if err != nil {
		t.Fatalf("Render(no-hero): %v", err)
	}
	s := string(html)
	if !strings.Contains(s, "pb-manga-spot--no-hero") {
		t.Errorf("no-hero class missing:\n%s", s)
	}
	if strings.Contains(s, "mc-spot__hero-wrap") {
		t.Errorf("hero wrap must be absent when show_hero=false:\n%s", s)
	}
	if !strings.Contains(s, `class="mc-spot__cta" data-spot-link`) {
		t.Errorf("no-hero must render the inline CTA:\n%s", s)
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
	if strings.Contains(s, "<img src=x") || strings.Contains(s, "onerror=alert") {
		t.Errorf("blurb tags not stripped:\n%s", s)
	}
	// stripTags must remove the tag so no escaped tag soup (\u0026lt;img ...) leaks
	// into the desc text either — html/template would escape, not remove, it.
	if strings.Contains(s, "&lt;img") || strings.Contains(s, "onerror") {
		t.Errorf("blurb tag soup leaked into desc (stripTags ineffective):\n%s", s)
	}
	if !strings.Contains(s, "危险内容") {
		t.Errorf("blurb text lost after stripping:\n%s", s)
	}
	// the name text must be escaped so it renders as text, not markup.
	if !strings.Contains(s, "&lt;script&gt;") {
		t.Errorf("expected escaped script tag in output:\n%s", s)
	}
}

func testRenderNoBlurb(t *testing.T) {
	items := []Item{{Name: "海贼王", URL: "/manga/2", Pic: "/img/2.jpg"}}
	html, err := Render(DefaultProps(), items)
	if err != nil {
		t.Fatalf("Render(no-blurb): %v", err)
	}
	s := string(html)
	if !strings.Contains(s, `data-lang="pb_no_blurb"`) || !strings.Contains(s, "暂无简介") {
		t.Errorf("empty blurb must render the 暂无简介 fallback:\n%s", s)
	}
}

func testFaultInvalidProps(t *testing.T) {
	// Invalid props must return an error and never panic or emit partial HTML.
	items := []Item{{Name: "x", URL: "/manga/1", Pic: "/i.jpg"}}
	if _, err := Render(Props{Bind: "bogus"}, items); err == nil {
		t.Fatal("Render with invalid bind must error")
	}
	if _, err := Render(Props{Num: 999}, items); err == nil {
		t.Fatal("Render with num out of range must error")
	}
}
