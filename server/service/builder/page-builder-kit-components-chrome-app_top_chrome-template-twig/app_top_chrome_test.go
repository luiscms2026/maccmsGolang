package apptopchrome

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, d Data) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, d); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func baseData() Data {
	return Data{
		Brand:             "测试站",
		Logo:              "https://cdn.example.test/logo.webp",
		Tab:               "home",
		Path:              "/",
		TemplateAssetPath: "https://cdn.example.test/tpl/",
		ShortURL:          "/short",
		ArtURL:            "/art",
		MangaURL:          "/manga",
		RankURL:           "/rank",
		SearchURL:         "/vod/search",
		BuyURL:            "/user/buy",
		ArtLabel:          ModuleLabel{Name: "文章", Lang: "string_art"},
		MangaLabel:        ModuleLabel{Name: "漫画", Lang: "string_manga"},
	}
}

// TestRenderGuestHeader asserts the guest home header renders the v11 fragment:
// logo, channel nav with the home tab highlighted, search link, gift action and
// the guest login link, all without any JavaScript dependency.
func TestRenderGuestHeader(t *testing.T) {
	got := render(t, baseData())

	if !strings.HasPrefix(got, `<header class="np2-top" data-component="app_top_chrome">`) {
		t.Errorf("header open mismatch:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="测试站"`) {
		t.Errorf("logo aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="np2-top__logo-img" src="https://cdn.example.test/logo.webp" alt="测试站" width="100" height="46" decoding="async">`) {
		t.Errorf("logo img mismatch:\n%s", got)
	}
	// Home tab highlighted and aria-current set.
	if !strings.Contains(got, `<a href="/" class="is-on" aria-current="page" data-lang="string_home">首页</a>`) {
		t.Errorf("home channel not active:\n%s", got)
	}
	// Module labels render their names and conditional data-lang.
	if !strings.Contains(got, `<a href="/art" class="" data-lang="string_art">文章</a>`) {
		t.Errorf("art channel mismatch:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/manga" class="" data-lang="string_manga">漫画</a>`) {
		t.Errorf("manga channel mismatch:\n%s", got)
	}
	// No chips -> no chip strip.
	if strings.Contains(got, "np2-top__chips") {
		t.Errorf("empty chips must not render the chip strip:\n%s", got)
	}
	// Search entry is a link (embed_search false), not a form.
	if !strings.Contains(got, `<a class="np2-top__search" href="/vod/search">`) {
		t.Errorf("search link missing:\n%s", got)
	}
	if strings.Contains(got, "np2-top__search-form") {
		t.Errorf("search form must not render when embed_search is false:\n%s", got)
	}
	// Gift and guest login.
	if !strings.Contains(got, `<a class="np2-top__gift" href="/user/buy" aria-label="福利" title="福利"`) {
		t.Errorf("gift action missing:\n%s", got)
	}
	if !strings.Contains(got, `data-auth-open="login"`) {
		t.Errorf("guest login link missing:\n%s", got)
	}
	if strings.Contains(got, "np2-top__user-dd") {
		t.Errorf("guest must not render the member dropdown:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("component must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEscapesBrandAndLabels is the negative XSS case: untrusted brand,
// module label and chip names are escaped and never emitted as raw markup.
func TestRenderEscapesBrandAndLabels(t *testing.T) {
	d := baseData()
	d.Brand = `<img src=x onerror=alert(1)>`
	d.ArtLabel = ModuleLabel{Name: `文章<b>危险</b>`, Lang: "string_art"}
	d.Chips = []Chip{{TypeID: 1, TypeName: `电影"引号"&`, TypeURL: "/type/1"}}

	got := render(t, d)

	if strings.Contains(got, "<img src=x onerror") {
		t.Errorf("raw brand markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("escaped brand missing:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("raw label markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "文章&lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped art label missing:\n%s", got)
	}
	if strings.Contains(got, `电影"引号"&`) {
		t.Errorf("chip name quotes/ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `电影&#34;引号&#34;&amp;`) {
		t.Errorf("escaped chip name missing:\n%s", got)
	}
}

// TestRenderNeutralizesUnsafeURLs is the negative URL case: javascript: scheme
// in a URL attribute is neutralized to #ZgotmplZ, never emitted verbatim.
func TestRenderNeutralizesUnsafeURLs(t *testing.T) {
	d := baseData()
	d.Logo = "javascript:alert(1)"
	d.Chips = []Chip{{TypeID: 1, TypeName: "电影", TypeURL: "javascript:alert(2)"}}

	got := render(t, d)

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderActiveTabRank asserts the rank tab highlights the rank channel and
// the rank chip, and the recommend chip stays inactive.
func TestRenderActiveTabRank(t *testing.T) {
	d := baseData()
	d.Tab = "rank"
	d.Chips = []Chip{{TypeID: 1, TypeName: "电影", TypeURL: "/type/1"}}
	d.ChipHome = "/rank"
	d.ChipOnRank = true

	got := render(t, d)

	if !strings.Contains(got, `<a href="/rank" class="is-on" aria-current="page" data-lang="site_map_rank">排行</a>`) {
		t.Errorf("rank channel not active:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/rank" class="np2-top__chip-rank is-on" data-lang="site_map_rank">排行</a>`) {
		t.Errorf("rank chip not active:\n%s", got)
	}
	// Recommend chip must not be active when rank is on.
	if !strings.Contains(got, `<a href="/rank" data-lang="string_vod_recommend">推荐</a>`) {
		t.Errorf("recommend chip must not be active under rank tab:\n%s", got)
	}
}

// TestRenderChips asserts the chip strip highlights the matching type id and
// leaves the others inactive; recommend is active when ChipOnType==0.
func TestRenderChips(t *testing.T) {
	d := baseData()
	d.Chips = []Chip{
		{TypeID: 3, TypeName: "动作", TypeURL: "/type/3"},
		{TypeID: 5, TypeName: "喜剧", TypeURL: "/type/5"},
	}
	d.ChipHome = "/"
	d.ChipOnType = 5

	got := render(t, d)

	if !strings.Contains(got, `<header class="np2-top np2-top--with-chips" data-component="app_top_chrome">`) {
		t.Errorf("with-chips class missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/5" class="is-on">喜剧</a>`) {
		t.Errorf("matching chip not active:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/3">动作</a>`) {
		t.Errorf("non-matching chip must stay inactive (no class attr):\n%s", got)
	}
	// ChipOnType != 0 -> recommend inactive.
	if !strings.Contains(got, `<a href="/" data-lang="string_vod_recommend">推荐</a>`) {
		t.Errorf("recommend chip active when a type chip is on:\n%s", got)
	}

	// ChipOnType == 0 -> recommend active.
	d.ChipOnType = 0
	got = render(t, d)
	if !strings.Contains(got, `<a href="/" class="is-on" data-lang="string_vod_recommend">推荐</a>`) {
		t.Errorf("recommend chip must be active when ChipOnType==0:\n%s", got)
	}
}

// TestRenderEmbedSearch asserts the inline search form renders with the value,
// the clear link only when a keyword is present, and autofocus only when empty.
func TestRenderEmbedSearch(t *testing.T) {
	d := baseData()
	d.EmbedSearch = true
	d.SearchWD = "合成词"

	got := render(t, d)
	if !strings.Contains(got, `<form class="np2-top__search-form" method="get" action="/vod/search" role="search">`) {
		t.Errorf("search form missing:\n%s", got)
	}
	if !strings.Contains(got, `name="wd"`) {
		t.Errorf("search input name missing:\n%s", got)
	}
	if !strings.Contains(got, `value="合成词"`) {
		t.Errorf("search value missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="np2-top__search-clear" href="/vod/search" aria-label="清除"`) {
		t.Errorf("clear link must render when a keyword is present:\n%s", got)
	}
	if strings.Contains(got, "autofocus") {
		t.Errorf("autofocus must be absent when a keyword is present:\n%s", got)
	}

	d.SearchWD = ""
	got = render(t, d)
	if strings.Contains(got, "np2-top__search-clear") {
		t.Errorf("clear link must be absent when the keyword is empty:\n%s", got)
	}
	if !strings.Contains(got, "autofocus") {
		t.Errorf("autofocus missing when the keyword is empty:\n%s", got)
	}
}

// TestRenderLoggedInUser asserts the member dropdown renders the nick/group,
// avatar image and the five menu links.
func TestRenderLoggedInUser(t *testing.T) {
	d := baseData()
	d.User = &User{
		NickName:  "张三",
		GroupName: "VIP",
		AvatarSrc: "https://cdn.example.test/avatar/1.webp",
		UserURL:   "/user/index",
		FavsURL:   "/user/favs",
		PlaysURL:  "/user/plays",
		InfoURL:   "/user/info",
		LogoutURL: "/user/logout",
	}

	got := render(t, d)

	if !strings.Contains(got, `aria-label="用户菜单 张三"`) {
		t.Errorf("user button aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang-vars='{"name": &#34;张三&#34;}'`) {
		t.Errorf("data-lang-vars JSON missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<img class="user-dd__head-avatar" src="https://cdn.example.test/avatar/1.webp" alt="张三" width="32" height="32" decoding="async">`) {
		t.Errorf("avatar image missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="user-dd__head-name">张三</span>`) {
		t.Errorf("nick name missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="user-dd__head-meta">VIP</span>`) {
		t.Errorf("group name missing:\n%s", got)
	}
	for _, href := range []string{"/user/index", "/user/favs", "/user/plays", "/user/info", "/user/logout"} {
		if !strings.Contains(got, `href="`+href+`"`) {
			t.Errorf("menu link %q missing:\n%s", href, got)
		}
	}
	if strings.Contains(got, "data-auth-open=\"login\"") {
		t.Errorf("guest login link must be absent when logged in:\n%s", got)
	}
}

// TestRenderFallbackAvatar asserts an empty avatar src renders the inline SVG
// fallback span, mirroring user_avatar.twig's fallback branch.
func TestRenderFallbackAvatar(t *testing.T) {
	d := baseData()
	d.User = &User{NickName: "李四", UserURL: "/user/index"}

	got := render(t, d)

	if !strings.Contains(got, `<span class="user-dd__head-avatar pb-avatar-fallback" style="width:32px;height:32px;" role="img" aria-label="李四" data-pb-avatar-fallback="1">`) {
		t.Errorf("fallback avatar span missing:\n%s", got)
	}
	if strings.Contains(got, `user-dd__head-avatar" src=`) {
		t.Errorf("avatar image must not render when src is empty:\n%s", got)
	}
}

// TestRenderUnknownTab asserts an unknown tab (faithful to v11's free-string
// tab) renders no highlighted channel and no chip auto-resolution, without
// erroring.
func TestRenderUnknownTab(t *testing.T) {
	d := baseData()
	d.Tab = "bogus"

	got := render(t, d)

	for _, s := range []string{`class="is-on"`, `aria-current="page"`} {
		if strings.Contains(got, s) {
			t.Errorf("unknown tab must not highlight any channel (%q found):\n%s", s, got)
		}
	}
}

// TestNormalizeProps locks the v11 default chain: blank tab -> "home", logo
// trimmed, unknown tab preserved (the sanitizer does not reject it).
func TestNormalizeProps(t *testing.T) {
	if got := NormalizeProps(Props{}); got.Tab != "home" || got.EmbedSearch || got.Logo != "" {
		t.Errorf("empty props normalize = %+v, want tab=home", got)
	}
	if got := NormalizeProps(Props{Tab: "  rank  ", Logo: "  /logo.webp  "}); got.Tab != "rank" || got.Logo != "/logo.webp" {
		t.Errorf("trim normalize = %+v", got)
	}
	got := NormalizeProps(Props{Tab: "bogus"})
	if got.Tab != "bogus" {
		t.Errorf("unknown tab must be preserved, got %q", got.Tab)
	}
	if !IsKnownTab("home") || !IsKnownTab("mine") || IsKnownTab("bogus") {
		t.Errorf("IsKnownTab misclassifies tab options")
	}
}

// TestSchema locks the component.json mirror.
func TestSchema(t *testing.T) {
	s := Schema()
	if s.ID != "app_top_chrome" || s.LabelKey != "admin/themedesign/pb_block_app_top_chrome" {
		t.Errorf("schema id/label_key mismatch: %+v", s)
	}
	if s.Category != "chrome" || s.Kind != "chrome" || s.Palette || !s.PaletteInject || s.StyleMode != "peer" {
		t.Errorf("schema metadata mismatch: %+v", s)
	}
	if !reflect.DeepEqual(s.Assets, map[string]string{"css": "style.css", "js": "script.js"}) {
		t.Errorf("schema assets mismatch: %+v", s.Assets)
	}
	tab, ok := s.Props["tab"]
	if !ok || tab.Type != "string" || tab.Default != "home" || tab.Trait != "select" {
		t.Errorf("tab prop schema mismatch: %+v", tab)
	}
	if !reflect.DeepEqual(tab.Options, []string{"home", "short", "art", "manga", "rank", "mine"}) {
		t.Errorf("tab options mismatch: %+v", tab.Options)
	}
	if e, ok := s.Props["embed_search"]; !ok || e.Type != "boolean" || e.Default != false {
		t.Errorf("embed_search prop schema mismatch: %+v", e)
	}
	if l, ok := s.Props["logo"]; !ok || l.Type != "image" || l.Default != "" {
		t.Errorf("logo prop schema mismatch: %+v", l)
	}
	if !reflect.DeepEqual(s.Context.PageTypes, []string{"home", "list", "detail", "play", "member", "rank", "search"}) {
		t.Errorf("context pageTypes mismatch: %+v", s.Context.PageTypes)
	}
	if !reflect.DeepEqual(s.Context.Requires, []string{"maccms", "user"}) {
		t.Errorf("context requires mismatch: %+v", s.Context.Requires)
	}
}

// TestPropsJSONContract locks the props wire shape (field names and order).
func TestPropsJSONContract(t *testing.T) {
	p := Props{Tab: "home", EmbedSearch: true, Logo: "/logo.webp"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"tab":"home","embed_search":true,"logo":"/logo.webp"}`
	if string(b) != want {
		t.Errorf("props marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestResolveLogo locks the v11 logo chain: props over theme, prefix passthrough,
// default path and the mac_url_img fallback.
func TestResolveLogo(t *testing.T) {
	imgURL := func(s string) string { return "https://img.test/" + s }

	if got := ResolveLogo("", "", "https://tpl/", imgURL); got != "https://tpl/asset/img/logo.webp" {
		t.Errorf("default logo = %q", got)
	}
	if got := ResolveLogo("/props.webp", "/theme.webp", "https://tpl/", imgURL); got != "/props.webp" {
		t.Errorf("props logo = %q", got)
	}
	if got := ResolveLogo("", "/theme.webp", "https://tpl/", imgURL); got != "/theme.webp" {
		t.Errorf("theme logo = %q", got)
	}
	if got := ResolveLogo("https://a/b.webp", "", "https://tpl/", imgURL); got != "https://a/b.webp" {
		t.Errorf("absolute logo = %q", got)
	}
	if got := ResolveLogo("//a/b.webp", "", "", imgURL); got != "//a/b.webp" {
		t.Errorf("protocol-relative logo = %q", got)
	}
	if got := ResolveLogo("rel.webp", "", "https://tpl/", imgURL); got != "https://img.test/rel.webp" {
		t.Errorf("mac_url_img fallback = %q", got)
	}
	if got := ResolveLogo("rel.webp", "", "https://tpl/", nil); got != "rel.webp" {
		t.Errorf("nil imgURL must return raw = %q", got)
	}
}

// TestBrandOf locks the v11 brand derivation (default NP2, first " - " split).
func TestBrandOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"站点 - 副标题", "站点"},
		{"站点", "站点"},
		{"", "NP2"},
		{"  ", "NP2"},
		{"A - B - C", "A"},
	}
	for _, c := range cases {
		if got := BrandOf(c.in); got != c.want {
			t.Errorf("BrandOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestDefaultTabAndChipHome locks the tab/home chains.
func TestDefaultTabAndChipHome(t *testing.T) {
	if got := DefaultTab("", ""); got != "home" {
		t.Errorf("DefaultTab(empty) = %q", got)
	}
	if got := DefaultTab("art", ""); got != "art" {
		t.Errorf("DefaultTab(props) = %q", got)
	}
	if got := DefaultTab("art", "manga"); got != "manga" {
		t.Errorf("np2Tab must win = %q", got)
	}

	if got := ChipHomeFor("manga", "/", "/art", "/manga", ""); got != "/manga" {
		t.Errorf("manga chip home = %q", got)
	}
	if got := ChipHomeFor("art", "/", "/art", "/manga", ""); got != "/art" {
		t.Errorf("art chip home = %q", got)
	}
	if got := ChipHomeFor("home", "", "/art", "/manga", ""); got != "/" {
		t.Errorf("home chip home default = %q", got)
	}
	if got := ChipHomeFor("home", "/", "/art", "/manga", "/custom"); got != "/custom" {
		t.Errorf("np2ChipHome must win = %q", got)
	}
}
