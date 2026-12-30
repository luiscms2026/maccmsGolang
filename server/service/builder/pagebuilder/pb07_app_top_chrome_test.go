package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	apptopchrome "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-app_top_chrome-template-twig"
)

// TestPB07 is the PB07 entry: it locks the app_top_chrome component wiring —
// the preset/page-tree -> typed-props -> HTML chain through the apptopchrome
// component — under stable sub-test names so `go test -run '^TestPB07$'`
// selects every case instead of matching zero tests.
func TestPB07(t *testing.T) {
	t.Run("np2_seed_renders_header", testAppTopChromeNp2Seed)
	t.Run("props_defaults_match_component_json", testAppTopChromeDefaults)
	t.Run("props_custom_tab_and_embed_search", testAppTopChromeCustom)
	t.Run("logo_chain", testAppTopChromeLogoChain)
	t.Run("brand_and_chips", testAppTopChromeBrandChips)
	t.Run("guest_vs_member_user", testAppTopChromeUser)
	t.Run("coerce_and_escape", testAppTopChromeEscape)
	t.Run("page_without_app_top_chrome_is_noop", testAppTopChromeNoBlock)
}

func renderAppTopChromeBlock(t *testing.T, block map[string]any, rt AppTopChromeRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderAppTopChrome(&buf, block, rt); err != nil {
		t.Fatalf("RenderAppTopChrome: %v", err)
	}
	return buf.String()
}

// appTopChromeRuntime returns a runtime with the resolved nav URLs, module
// labels and path, so the header renders assertable links.
func appTopChromeRuntime() AppTopChromeRuntime {
	return AppTopChromeRuntime{
		SiteName:          "测试站",
		Path:              "/",
		TemplateAssetPath: "/theme/",
		ShortURL:          "/label/short",
		ArtURL:            "/art/index",
		MangaURL:          "/manga/index",
		RankURL:           "/label/rank",
		SearchURL:         "/vod/search",
		BuyURL:            "/user/buy",
		ArtLabel:          apptopchrome.ModuleLabel{Name: "小说", Lang: "string_art"},
		MangaLabel:        apptopchrome.ModuleLabel{Name: "漫画", Lang: "string_manga"},
	}
}

func testAppTopChromeNp2Seed(t *testing.T) {
	seed, ok := HomepageSeed("preset-np2")
	if !ok {
		t.Fatal("preset-np2 homepage seed missing")
	}
	block := FindAppTopChromeBlock(seed)
	if block == nil {
		t.Fatal("preset-np2 seed has no app_top_chrome block in site_header")
	}

	out := renderAppTopChromeBlock(t, block, appTopChromeRuntime())
	for _, want := range []string{
		`<header class="np2-top" data-component="app_top_chrome">`,
		`class="np2-top__logo"`,
		`class="np2-top__channels"`,
		`data-lang="string_home"`,
		`data-lang="string_short_video"`,
		`data-lang="string_manga"`,
		`href="/label/rank"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("np2 seed render missing %q\nfull: %s", want, out)
		}
	}
	// seed props: tab=home, embed_search=false -> search link (not form).
	if strings.Contains(out, `np2-top__search-form`) {
		t.Fatal("np2 seed (embed_search=false) must render the search link, not the form")
	}
	if !strings.Contains(out, `class="np2-top__search"`) {
		t.Fatal("np2 seed must render the search entry link")
	}

	// the full page-tree entry renders the same block.
	var buf bytes.Buffer
	found, err := RenderAppTopChromePage(&buf, seed, appTopChromeRuntime())
	if err != nil || !found {
		t.Fatalf("RenderAppTopChromePage = (%v, %v), want (true, nil)", found, err)
	}
	if buf.String() != out {
		t.Fatalf("RenderAppTopChromePage output differs from RenderAppTopChrome")
	}
}

func testAppTopChromeDefaults(t *testing.T) {
	out := renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, appTopChromeRuntime())
	// default tab home -> the home channel carries is-on + aria-current.
	if !strings.Contains(out, `class="is-on" aria-current="page" data-lang="string_home"`) {
		t.Fatal("defaults: home channel must be highlighted (tab=home)")
	}
}

func testAppTopChromeCustom(t *testing.T) {
	block := map[string]any{
		"component": "app_top_chrome",
		"props":     map[string]any{"tab": "manga", "embed_search": true},
	}
	out := renderAppTopChromeBlock(t, block, appTopChromeRuntime())
	if !strings.Contains(out, `np2-top__search-form`) {
		t.Fatal("embed_search=true must render the inline search form")
	}
	// tab=manga: the manga channel link carries is-on + aria-current.
	if !strings.Contains(out, `href="/manga/index" class="is-on" aria-current="page"`) {
		t.Fatal("tab=manga must highlight the manga channel")
	}
}

func testAppTopChromeLogoChain(t *testing.T) {
	rt := appTopChromeRuntime()
	rt.ThemeLogo = "theme-logo.png"

	// props.logo wins over theme logo.
	out := renderAppTopChromeBlock(t, map[string]any{
		"component": "app_top_chrome",
		"props":     map[string]any{"logo": "https://cdn.example.com/props.png"},
	}, rt)
	if !strings.Contains(out, `src="https://cdn.example.com/props.png"`) {
		t.Fatal("props.logo must win over theme logo")
	}

	// theme logo wins over the default asset/img/logo.webp.
	out = renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, rt)
	if !strings.Contains(out, `src="theme-logo.png"`) {
		t.Fatal("theme logo must win over the default logo.webp")
	}

	// no logo anywhere -> path_tpl + asset/img/logo.webp.
	out = renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, appTopChromeRuntime())
	if !strings.Contains(out, `src="/theme/asset/img/logo.webp"`) {
		t.Fatal("default logo must be path_tpl + asset/img/logo.webp")
	}
}

func testAppTopChromeBrandChips(t *testing.T) {
	rt := appTopChromeRuntime()
	rt.SiteName = "长站点名称 - 副标题"
	rt.Chips = []apptopchrome.Chip{
		{TypeID: 1, TypeName: "电影", TypeURL: "/type/1"},
		{TypeID: 2, TypeName: "电视剧", TypeURL: "/type/2"},
	}
	out := renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, rt)

	// brand is the part before the first " - ".
	if !strings.Contains(out, `aria-label="长站点名称"`) {
		t.Fatal("brand must strip the ' - ' suffix")
	}
	if strings.Contains(out, "副标题") {
		t.Fatal("brand must not contain the suffix after ' - '")
	}
	// chips render.
	if !strings.Contains(out, `np2-top--with-chips`) {
		t.Fatal("chips must add the with-chips modifier")
	}
	for _, want := range []string{`href="/type/1"`, `>电影<`, `>电视剧<`} {
		if !strings.Contains(out, want) {
			t.Fatalf("chips: missing %q\nfull: %s", want, out)
		}
	}
}

func testAppTopChromeUser(t *testing.T) {
	// guest (nil user) -> login link.
	out := renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, appTopChromeRuntime())
	if !strings.Contains(out, `data-auth-open="login"`) {
		t.Fatal("guest must render the login link")
	}
	if strings.Contains(out, `data-user-dd`) {
		t.Fatal("guest must not render the user dropdown")
	}

	// member (non-nil user) -> dropdown.
	rt := appTopChromeRuntime()
	rt.User = &apptopchrome.User{
		NickName:  "张三",
		GroupName: "VIP",
		UserURL:   "/user/index",
		FavsURL:   "/user/favs",
		PlaysURL:  "/user/plays",
		InfoURL:   "/user/info",
		LogoutURL: "/user/logout",
	}
	out = renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, rt)
	if !strings.Contains(out, `data-user-dd`) {
		t.Fatal("member must render the user dropdown")
	}
	if !strings.Contains(out, "张三") {
		t.Fatal("member dropdown missing nick name")
	}
	if strings.Contains(out, `data-auth-open="login"`) {
		t.Fatal("member must not render the login link")
	}
}

func testAppTopChromeEscape(t *testing.T) {
	rt := appTopChromeRuntime()
	rt.SiteName = `<script>alert(1)</script>`
	out := renderAppTopChromeBlock(t, map[string]any{"component": "app_top_chrome"}, rt)
	if strings.Contains(out, "<script>") {
		t.Fatal("site name must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("site name must render as escaped text")
	}

	// a javascript: logo URL is neutralized.
	out = renderAppTopChromeBlock(t, map[string]any{
		"component": "app_top_chrome",
		"props":     map[string]any{"logo": "javascript:alert(1)"},
	}, appTopChromeRuntime())
	if strings.Contains(out, `src="javascript:`) {
		t.Fatal("javascript: logo URL must be neutralized")
	}
}

func testAppTopChromeNoBlock(t *testing.T) {
	// preset-clean homepage has an empty site_header: no app_top_chrome block.
	clean, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean seed missing")
	}
	if FindAppTopChromeBlock(clean) != nil {
		t.Fatal("preset-clean seed must have no app_top_chrome block")
	}
	var buf bytes.Buffer
	found, err := RenderAppTopChromePage(&buf, clean, appTopChromeRuntime())
	if err != nil {
		t.Fatalf("RenderAppTopChromePage(clean) = error %v", err)
	}
	if found {
		t.Fatal("RenderAppTopChromePage(clean) must report found=false")
	}
	if buf.Len() != 0 {
		t.Fatalf("RenderAppTopChromePage(clean) wrote %d bytes, want 0", buf.Len())
	}
}
