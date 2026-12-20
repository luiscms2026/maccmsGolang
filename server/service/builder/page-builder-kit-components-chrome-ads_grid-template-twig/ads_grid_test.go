package adsgrid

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
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 2 {
		t.Fatalf("Schema() has %d props, want 2", len(s))
	}
	variant, ok := s["variant"]
	if !ok || variant.Type != "string" || variant.Trait != "select" {
		t.Fatalf("variant schema = %+v, want string/select", variant)
	}
	if len(variant.Options) != 2 || variant.Options[0] != "default" || variant.Options[1] != "splash" {
		t.Fatalf("variant options = %v, want [default splash]", variant.Options)
	}
	if variant.Default != "default" {
		t.Fatalf("variant default = %v, want default", variant.Default)
	}
	items, ok := s["items"]
	if !ok || items.Type != "array" || items.Trait != "ads_grid_items" {
		t.Fatalf("items schema = %+v, want array/ads_grid_items", items)
	}
	def, ok := items.Default.([]Item)
	if !ok || len(def) != 10 {
		t.Fatalf("items default = %#v, want 10 items", items.Default)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "ads_grid" {
		t.Fatalf("ID = %q, want ads_grid", m.ID)
	}
	if m.Category != "chrome" || m.Kind != "content" || m.StyleMode != "component" {
		t.Fatalf("category/kind/styleMode = %q/%q/%q", m.Category, m.Kind, m.StyleMode)
	}
	if !m.Palette {
		t.Fatalf("palette = false, want true")
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PageTypes) != 7 || m.PageTypes[0] != "home" || m.PageTypes[6] != "gbook" {
		t.Fatalf("pageTypes = %v, want 7 entries [home .. gbook]", m.PageTypes)
	}
	if len(m.Requires) != 1 || m.Requires[0] != "maccms" {
		t.Fatalf("requires = %v, want [maccms]", m.Requires)
	}
	if len(m.Props) != 2 {
		t.Fatalf("meta props = %d, want 2", len(m.Props))
	}
}

func TestDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Variant != "default" {
		t.Fatalf("DefaultProps().Variant = %q, want default", p.Variant)
	}
	if len(p.Items) != 10 {
		t.Fatalf("DefaultProps().Items has %d entries, want 10", len(p.Items))
	}
	if p.Items[0].ID != "ad_vip" || p.Items[0].Label != "会员福利" || p.Items[0].Cover == "" {
		t.Fatalf("DefaultProps().Items[0] = %+v", p.Items[0])
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps() invalid: %v", err)
	}
	// DefaultProps must not alias the shared DefaultItems slice.
	p.Items[0].ID = "mutated"
	if DefaultItems[0].ID != "ad_vip" {
		t.Fatalf("DefaultProps() aliases DefaultItems (mutated shared slice)")
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		p    Props
		want bool // true = valid
	}{
		{"default valid", Props{Variant: "default"}, true},
		{"splash valid", Props{Variant: "splash", Items: []Item{{ID: "ad_1", Label: "电影"}}}, true},
		{"unknown variant", Props{Variant: "hero"}, false},
		{"empty variant", Props{Variant: ""}, false},
		{"case sensitive", Props{Variant: "Splash"}, false},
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
		want string
	}{
		{"empty falls back to default", Props{}, VariantDefault},
		{"unknown falls back to default", Props{Variant: "hero"}, VariantDefault},
		{"whitespace trim", Props{Variant: " splash "}, VariantSplash},
		{"valid preserved", Props{Variant: "splash"}, VariantSplash},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.in.Normalize()
			if got.Variant != c.want {
				t.Fatalf("Normalize().Variant = %q, want %q", got.Variant, c.want)
			}
		})
	}
}

func TestRenderDefaultItems(t *testing.T) {
	// The designer-side default: 10 slots with covers, no lang keys.
	out := render(t, DefaultProps(), nil)

	if !strings.Contains(out, `<div class="pb-ads-grid"`) {
		t.Fatalf("missing grid wrapper:\n%s", out)
	}
	if strings.Contains(out, "pb-ads-grid--splash") {
		t.Fatalf("default variant must not be splash:\n%s", out)
	}
	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 10 {
		t.Fatalf("item count = %d, want 10:\n%s", got, out)
	}
	// id->route fallback: empty href resolves via routeForID.
	for _, want := range []string{
		`href="user/index"`, // ad_vip
		`href="vod/index"`,  // ad_hot
		`href="label/rank"`, // ad_rank
		`href="manga/index"`,
		`href="art/index"`, // ad_novel
		`href="user/buy"`,  // ad_coin
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// tile colour cycles 1..5.
	for c := 1; c <= 5; c++ {
		if got := strings.Count(out, `pb-ads-grid__tile--c`+string(rune('0'+c))); got != 2 {
			t.Errorf("tile colour c%d count = %d, want 2:\n%s", c, got, out)
		}
	}
	// no data-lang for designer-side defaults (no lang key).
	if strings.Contains(out, "data-lang=") {
		t.Errorf("default items must not emit data-lang:\n%s", out)
	}
	// covers are "/"-prefixed so emitted as-is.
	if !strings.Contains(out, `src="/upload/images/20260824-1/ec798fdebb7e11fce71abd4a0f85135a.jpg"`) {
		t.Errorf("first cover not emitted as-is:\n%s", out)
	}
}

func TestRenderExampleFallback(t *testing.T) {
	// items unset -> the ten built-in example slots (empty cover, lang keys).
	out := render(t, Props{Variant: "default"}, &Resolvers{
		LangKnown: func(label, lang string) bool { return strings.HasPrefix(lang, "pb_ad_") },
	})

	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 10 {
		t.Fatalf("example item count = %d, want 10:\n%s", got, out)
	}
	// lang keys present -> data-lang emitted.
	if !strings.Contains(out, `data-lang="pb_ad_vip"`) {
		t.Errorf("missing data-lang for example slot:\n%s", out)
	}
	if got := strings.Count(out, `data-lang="pb_ad_`); got != 10 {
		t.Errorf("data-lang count = %d, want 10:\n%s", got, out)
	}
	// empty covers -> colour tile only, no <img>.
	if strings.Contains(out, "<img") {
		t.Errorf("example items have empty covers, must not emit <img>:\n%s", out)
	}
	// labels are captions.
	if !strings.Contains(out, `>会员福利</span>`) {
		t.Errorf("missing example caption:\n%s", out)
	}
}

func TestRenderNoLangKnown(t *testing.T) {
	// Same example fallback but no i18n dictionary: data-lang must be absent.
	out := render(t, Props{Variant: "default"}, nil)
	if strings.Contains(out, "data-lang=") {
		t.Errorf("data-lang emitted without LangKnown:\n%s", out)
	}
	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 10 {
		t.Fatalf("item count = %d, want 10:\n%s", got, out)
	}
}

func TestRenderExplicitEmpty(t *testing.T) {
	// Explicit empty array (non-splash) renders nothing.
	if out := render(t, Props{Variant: "default", Items: []Item{}}, nil); out != "" {
		t.Fatalf("explicit empty items must render nothing, got %q", out)
	}
	// Splash + explicit empty -> theme fallback partial (out of scope): nothing.
	if out := render(t, Props{Variant: "splash", Items: []Item{}}, nil); out != "" {
		t.Fatalf("splash explicit empty must render nothing, got %q", out)
	}
	// Splash + unset -> theme fallback partial: nothing.
	if out := render(t, Props{Variant: "splash"}, nil); out != "" {
		t.Fatalf("splash unset items must render nothing, got %q", out)
	}
}

func TestRenderSplashWithItems(t *testing.T) {
	items := []Item{
		{ID: "ad_1", Label: "电影", Href: "", Cover: ""},
		{ID: "ad_2", Label: "连续剧", Href: "", Cover: ""},
		{ID: "ad_3", Label: "综艺", Href: "", Cover: ""},
	}
	r := &Resolvers{Splash: &SplashSource{
		TopicURLs: []string{"/topic/1", "/topic/2"},
		TypeURLs:  []string{"/type/9", "/type/10", "/type/11"},
	}}
	out := render(t, Props{Variant: "splash", Items: items}, r)

	if !strings.Contains(out, `pb-ads-grid--splash np2-ads`) {
		t.Fatalf("missing splash classes:\n%s", out)
	}
	// splash hrefs: index 0,1 -> topic; index 2 -> type (topic[2] absent).
	for _, want := range []string{`href="/topic/1"`, `href="/topic/2"`, `href="/type/11"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// splash captions are not truncated.
	if !strings.Contains(out, `>连续剧</span>`) {
		t.Errorf("splash caption must not truncate:\n%s", out)
	}
}

func TestRenderSplashNoFeed(t *testing.T) {
	items := []Item{{ID: "ad_1", Label: "电影"}}
	out := render(t, Props{Variant: "splash", Items: items}, nil)
	if !strings.Contains(out, `href="vod/index"`) {
		t.Errorf("splash without feed must fall back to vod/index:\n%s", out)
	}
}

func TestRenderCapTruncationAndHref(t *testing.T) {
	items := []Item{
		{ID: "custom", Label: "超长标签内容测试", Href: "/", Cover: ""},
		{ID: "ad_vip", Label: "会员", Href: "https://example.com/x", Cover: ""},
		{ID: "", Label: "", Href: "", Cover: "/upload/c.jpg"}, // cover-only
	}
	out := render(t, Props{Variant: "default", Items: items}, nil)

	// cap truncated to 4 runes.
	if !strings.Contains(out, `>超长标签</span>`) {
		t.Errorf("cap not truncated to 4 runes:\n%s", out)
	}
	// href "/" treated as empty -> routeForID("custom") = vod/index.
	if !strings.Contains(out, `href="vod/index"`) {
		t.Errorf("href '/' must resolve to vod/index for unknown id:\n%s", out)
	}
	// external link.
	if !strings.Contains(out, `target="_blank" rel="noopener noreferrer"`) {
		t.Errorf("external link missing target/rel:\n%s", out)
	}
	// cover-only item: tile + img, no caption.
	if !strings.Contains(out, `src="/upload/c.jpg"`) {
		t.Errorf("cover-only item must emit img:\n%s", out)
	}
	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 3 {
		t.Fatalf("item count = %d, want 3:\n%s", got, out)
	}
}

func TestRenderSkipsEmptyAndColourCycle(t *testing.T) {
	items := []Item{
		{ID: "", Label: "", Href: "", Cover: ""}, // skipped, colour does not advance
		{ID: "a", Label: "甲"},
		{ID: "b", Label: "乙"},
		{ID: "c", Label: "丙"},
		{ID: "d", Label: "丁"},
		{ID: "e", Label: "戊"}, // sixth rendered -> colour c1 again
	}
	out := render(t, Props{Variant: "default", Items: items}, nil)

	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 5 {
		t.Fatalf("rendered item count = %d, want 5 (one skipped):\n%s", got, out)
	}
	// colour cycle is by rendered count: 甲 c1, 乙 c2, 丙 c3, 丁 c4, 戊 c5.
	if !strings.Contains(out, `tile--c1">`) || !strings.Contains(out, `tile--c5">`) {
		t.Errorf("colour cycle wrong:\n%s", out)
	}
}

func TestRenderLimitTen(t *testing.T) {
	items := make([]Item, 14)
	for i := range items {
		items[i] = Item{ID: "ad_1", Label: "广告"}
	}
	out := render(t, Props{Variant: "default", Items: items}, nil)
	if got := strings.Count(out, `class="pb-ads-grid__item"`); got != 10 {
		t.Fatalf("item count = %d, want 10 (slice(0,10)):\n%s", got, out)
	}
}

func TestRenderCoverResolution(t *testing.T) {
	items := []Item{
		{ID: "a", Label: "甲", Cover: "https://cdn.example/x.jpg"},
		{ID: "b", Label: "乙", Cover: "asset/foo/bar.jpg"},
		{ID: "c", Label: "丙", Cover: "page-builder-components/c.png"},
		{ID: "d", Label: "丁", Cover: "upload/raw/d.jpg"},
	}
	r := &Resolvers{
		AssetBase: "https://cdn.example/tpl/",
		ImageURL:  func(cover string) string { return "https://cdn.example/img/" + cover },
	}
	out := render(t, Props{Variant: "default", Items: items}, r)

	for _, want := range []string{
		`src="https://cdn.example/x.jpg"`,                 // absolute kept as-is
		`src="https://cdn.example/tpl/asset/foo/bar.jpg"`, // path_tpl prefix
		`src="https://cdn.example/tpl/page-builder-components/c.png"`,
		`src="https://cdn.example/img/upload/raw/d.jpg"`, // mac_url_img
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestRenderEscapesXSS(t *testing.T) {
	items := []Item{
		{ID: "x", Label: `<script>alert('x')</script>`, Href: "javascript:alert(1)", Cover: "javascript:alert(2)"},
	}
	out := render(t, Props{Variant: "default", Items: items}, nil)
	if strings.Contains(out, "<script>") {
		t.Errorf("label not escaped, raw <script> present:\n%s", out)
	}
	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: URL not neutralized:\n%s", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("label not HTML-escaped:\n%s", out)
	}
}

func TestExampleItemsUnmodified(t *testing.T) {
	// Lock the built-in example slot table (id/label/lang) so a refactor cannot
	// silently drift the template's fallback.
	want := []Item{
		{ID: "ad_vip", Label: "会员福利", Lang: "pb_ad_vip"},
		{ID: "ad_hot", Label: "热播推荐", Lang: "pb_ad_hot"},
		{ID: "ad_new", Label: "新片速递", Lang: "pb_ad_new"},
		{ID: "ad_rank", Label: "排行榜", Lang: "pb_ad_rank"},
		{ID: "ad_coin", Label: "充值有礼", Lang: "pb_ad_coin"},
		{ID: "ad_topic", Label: "精选专题", Lang: "pb_ad_topic"},
		{ID: "ad_manga", Label: "漫画专区", Lang: "pb_ad_manga"},
		{ID: "ad_novel", Label: "小说专区", Lang: "pb_ad_novel"},
		{ID: "ad_live", Label: "限时活动", Lang: "pb_ad_live"},
		{ID: "ad_more", Label: "更多精彩", Lang: "pb_ad_more"},
	}
	if !reflect.DeepEqual(ExampleItems, want) {
		t.Fatalf("ExampleItems drifted:\n got %+v\nwant %+v", ExampleItems, want)
	}
}
