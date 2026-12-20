package sitefooter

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
	t.Run("default_props_match_v11", testDefaultProps)
	t.Run("render_positive_defaults", testRenderDefaults)
	t.Run("render_positive_compact", testRenderCompact)
	t.Run("render_positive_custom_logo", testRenderCustomLogo)
	t.Run("render_positive_relative_logo_resolved", testRenderRelativeLogo)
	t.Run("render_positive_default_logo_marker", testRenderDefaultLogoMarker)
	t.Run("render_positive_type_rows_has_more", testRenderTypesHasMore)
	t.Run("render_positive_type_rows_sliced", testRenderTypesSliced)
	t.Run("render_positive_custom_links", testRenderCustomLinks)
	t.Run("render_positive_friend_links_text", testRenderFriendLinksText)
	t.Run("render_positive_friend_links_logo", testRenderFriendLinksLogo)
	t.Run("render_positive_copyright_prop", testRenderCopyrightProp)
	t.Run("render_positive_copyright_theme_design", testRenderCopyrightThemeDesign)
	t.Run("render_positive_auth_external", testRenderAuthExternal)
	t.Run("render_positive_brand_label_split", testRenderBrandLabelSplit)
	t.Run("render_positive_brand_label_truncate", testRenderBrandLabelTruncate)
	t.Run("render_negative_invalid_variant_coerced", testRenderInvalidVariant)
	t.Run("render_negative_hide_nav", testRenderHideNav)
	t.Run("render_negative_hide_friends", testRenderHideFriends)
	t.Run("render_negative_hide_links", testRenderHideLinks)
	t.Run("render_negative_empty_custom_link_dropped", testRenderEmptyCustomLink)
	t.Run("render_negative_friend_link_filtered", testRenderFriendLinkFiltered)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_negative_javascript_href_neutralized", testRenderJSHref)
	t.Run("validate_negative_rejects_invalid_variant", testValidateInvalidVariant)
	t.Run("validate_negative_rejects_nonpositive_type_limit", testValidateTypeLimit)
	t.Run("validate_positive_accepts_defaults", testValidateDefaults)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// baseConfig returns a Config with a non-empty site name so copyright/title
// assertions are meaningful.
func baseConfig() Config {
	cfg := DefaultConfig()
	cfg.Context.SiteName = "演示站 - 高清影院"
	cfg.Context.SiteDescription = "精选影视，随时开播"
	return cfg
}

func typeRows(n int) []TypeRow {
	out := make([]TypeRow, n)
	for i := range out {
		out[i] = TypeRow{
			TypeID:   i + 1,
			TypeName: "分类" + string(rune('A'+i)),
			URL:      "/type/type" + string(rune('A'+i)),
		}
	}
	return out
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 7 {
		t.Fatalf("Schema() = %d entries, want 7", len(s))
	}
	want := map[string]PropSchema{
		"variant":      {Type: "enum", Default: "default", Values: []string{"default", "compact"}, Trait: "footer_variant"},
		"copyright":    {Type: "string", Default: "", Trait: "footer_copyright"},
		"show_nav":     {Type: "boolean", Default: true, Trait: "footer_show_nav"},
		"show_friends": {Type: "boolean", Default: true, Trait: "footer_show_friends"},
		"show_links":   {Type: "boolean", Default: true, Trait: "footer_show_links"},
		"logo":         {Type: "image", Default: ""},
		"type_limit":   {Type: "number", Default: 6, Trait: "footer_type_limit"},
	}
	for k, w := range want {
		got, ok := s[k]
		if !ok {
			t.Fatalf("Schema() missing %q: %v", k, s)
		}
		if got.Type != w.Type || got.Trait != w.Trait || got.Default != w.Default {
			t.Errorf("schema[%q] = %+v, want type=%q trait=%q default=%v", k, got, w.Type, w.Trait, w.Default)
		}
		if len(got.Values) != len(w.Values) {
			t.Errorf("schema[%q].Values = %v, want %v", k, got.Values, w.Values)
		}
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "site_footer" {
		t.Fatalf("ID = %q, want site_footer", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_site_footer" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want chrome/chrome/false", m.Category, m.Kind, m.Palette)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 7 {
		t.Fatalf("meta props = %d, want 7", len(m.Props))
	}
	wantTypes := []string{"home", "list", "detail", "play", "member", "rank", "gbook"}
	if len(m.Context.PageTypes) != len(wantTypes) {
		t.Fatalf("pageTypes = %v, want %v", m.Context.PageTypes, wantTypes)
	}
	for i := range wantTypes {
		if m.Context.PageTypes[i] != wantTypes[i] {
			t.Fatalf("pageTypes[%d] = %q, want %q", i, m.Context.PageTypes[i], wantTypes[i])
		}
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if p.Variant != "default" || *p.ShowNav != true || *p.ShowFriends != true || *p.ShowLinks != true || *p.TypeLimit != 6 {
		t.Fatalf("DefaultProps() = %+v", p)
	}
}

func testRenderDefaults(t *testing.T) {
	cfg := baseConfig()
	cfg.Types = typeRows(3)
	out := render(t, cfg)

	for _, want := range []string{
		`<link rel="stylesheet" href="/page-builder-components/site_footer/style.css">`,
		`<footer class="pb-site-footer pb-site-footer--default" role="contentinfo">`,
		`<div class="pb-site-footer__accent" aria-hidden="true"></div>`,
		// brand lockup (default logo) with the site name split at " - ".
		`class="brand brand--lockup"`,
		`>演示站</span>`,
		// tagline
		`class="pb-site-footer__tagline"`,
		`>精选影视，随时开播</p>`,
		// nav groups
		`data-lang-aria-label="footer_nav_aria"`,
		`data-lang="footer_categories">分类</p>`,
		`data-lang="footer_explore">探索</p>`,
		`data-lang="footer_about">关于</p>`,
		`data-lang="footer_user">用户</p>`,
		// type links
		`href="/type/typeA">分类A</a>`,
		`href="/type/typeC">分类C</a>`,
		// static links
		`href="/vod/last" data-lang="string_zuijingx">最近更新</a>`,
		`href="/label/rank" data-lang="string_rank">排行榜</a>`,
		`href="/topic/index" data-lang="string_topic">专题</a>`,
		`href="/gbook/index" data-lang="string_gbook">留言</a>`,
		// user group (internal)
		`href="/user/index" data-lang="string_mac_hyzx">会员中心</a>`,
		`href="/user/favs" data-lang="string_fav">收藏</a>`,
		// copyright fallback "© " + site name
		`class="pb-site-footer__copy">© 演示站 - 高清影院</p>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default output missing %q:\n%s", want, out)
		}
	}
	// No custom/friend sections with empty data.
	if strings.Contains(out, "pb-site-footer__custom") || strings.Contains(out, "pb-site-footer__friends") {
		t.Errorf("empty data must not render custom/friends sections:\n%s", out)
	}
}

func testRenderCompact(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Variant = "compact"
	cfg.Types = typeRows(2)
	out := render(t, cfg)

	for _, want := range []string{
		`<footer class="pb-site-footer pb-site-footer--compact" role="contentinfo">`,
		`<div class="pb-site-footer__strip">`,
		`<nav class="pb-site-footer__strip-nav" data-lang-aria-label="footer_nav_aria">`,
		`href="/type/typeA">分类A</a>`,
		`href="/map/index" data-lang="string_foot_ditu">网站地图</a>`,
		`<p class="pb-site-footer__meta-line">© 演示站 - 高清影院</p>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compact output missing %q:\n%s", want, out)
		}
	}
	// compact must not render the default-variant top/nav groups.
	for _, absent := range []string{"pb-site-footer__top", "pb-site-footer__nav", "footer_categories", "pb-site-footer__bottom"} {
		if strings.Contains(out, absent) {
			t.Errorf("compact output must not contain %q:\n%s", absent, out)
		}
	}
}

func testRenderCustomLogo(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Logo = "https://cdn.example.com/brand-mark-2026.png"
	out := render(t, cfg)

	if !strings.Contains(out, `<img class="pb-site-footer__logo" src="https://cdn.example.com/brand-mark-2026.png" alt="演示站 - 高清影院" decoding="async">`) {
		t.Errorf("custom logo <img> missing:\n%s", out)
	}
	if strings.Contains(out, "brand--lockup") {
		t.Errorf("custom logo must not render the brand lockup:\n%s", out)
	}
}

func testRenderRelativeLogo(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Logo = "uploads/logo-custom.png"
	cfg.ImgURL = func(s string) string { return "https://img.example.com/" + s }
	out := render(t, cfg)

	if !strings.Contains(out, `src="https://img.example.com/uploads/logo-custom.png"`) {
		t.Errorf("relative logo not resolved via imgURL:\n%s", out)
	}
}

func testRenderDefaultLogoMarker(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Logo = "https://cdn.example.com/logo.png" // contains "logo.png" marker
	out := render(t, cfg)

	if !strings.Contains(out, "brand--lockup") {
		t.Errorf("default-logo marker must render the brand lockup:\n%s", out)
	}
	if strings.Contains(out, "pb-site-footer__logo") {
		t.Errorf("default-logo marker must not render an <img>:\n%s", out)
	}
}

func testRenderTypesHasMore(t *testing.T) {
	cfg := baseConfig()
	cfg.Types = typeRows(7) // default type_limit 6 -> sliced + has more
	out := render(t, cfg)

	if !strings.Contains(out, `href="/map/index" data-lang="footer_categories_more">全部分类</a>`) {
		t.Errorf("has-more link missing:\n%s", out)
	}
	if strings.Contains(out, "分类G") {
		t.Errorf("7th type must be sliced away:\n%s", out)
	}
	if got := strings.Count(out, `class="pb-site-footer__group"`); got != 4 {
		t.Errorf("group count = %d, want 4 (分类/探索/关于/用户):\n%s", got, out)
	}
}

func testRenderTypesSliced(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.TypeLimit = intPtr(3)
	cfg.Types = typeRows(5)
	out := render(t, cfg)

	if !strings.Contains(out, "分类C") {
		t.Errorf("first 3 types must render:\n%s", out)
	}
	if strings.Contains(out, "分类D") || strings.Contains(out, "分类E") {
		t.Errorf("types beyond limit must be sliced:\n%s", out)
	}
	if !strings.Contains(out, `footer_categories_more`) {
		t.Errorf("has-more link missing when sliced:\n%s", out)
	}
}

func testRenderCustomLinks(t *testing.T) {
	cfg := baseConfig()
	cfg.ThemeDesign.Footer.Links = []CustomLink{
		{Text: "关于我们", URL: "/about"},
		{Text: "  联系我们  ", URL: " /contact "},
		{Text: "   ", URL: "/dropped"},
	}
	out := render(t, cfg)

	for _, want := range []string{
		`<div class="pb-site-footer__custom">`,
		`data-lang="footer_custom_links">快捷链接</span>`,
		`<a class="pb-site-footer__chip" href="/about" rel="nofollow">关于我们</a>`,
		`<a class="pb-site-footer__chip" href="/contact" rel="nofollow">联系我们</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("custom links output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/dropped") {
		t.Errorf("empty-text custom link must be dropped:\n%s", out)
	}
}

func testRenderFriendLinksText(t *testing.T) {
	cfg := baseConfig()
	cfg.FriendLinks = []FriendLink{
		{LinkName: "示例站", LinkURL: "https://example.com", LinkType: 0},
		{LinkName: "另一个", LinkURL: "https://other.example", LinkType: 0},
	}
	out := render(t, cfg)

	for _, want := range []string{
		`<div class="pb-site-footer__friends">`,
		`data-lang="string_friend_link">友情链接</span>`,
		`<a class="pb-site-footer__chip" href="https://example.com" rel="nofollow" title="示例站">`,
		`示例站`,
		`<a class="pb-site-footer__chip" href="https://other.example" rel="nofollow" title="另一个">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("friend links output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "--logo") {
		t.Errorf("text friend link must not carry --logo:\n%s", out)
	}
}

func testRenderFriendLinksLogo(t *testing.T) {
	cfg := baseConfig()
	cfg.FriendLinks = []FriendLink{
		{LinkName: "伙伴", LinkURL: "https://partner.example", LinkLogo: "uploads/partner.png", LinkType: 1},
	}
	out := render(t, cfg)

	for _, want := range []string{
		`class="pb-site-footer__chip pb-site-footer__chip--logo" href="https://partner.example" rel="nofollow" title="伙伴"`,
		`<img class="pb-friend-link-logo" src="uploads/partner.png" alt="伙伴" decoding="async" loading="lazy">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logo friend link output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `>伙伴</a>`) {
		t.Errorf("logo friend link must render an <img>, not text:\n%s", out)
	}
}

func testRenderCopyrightProp(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Copyright = " 版权所有 © 2026 "
	out := render(t, cfg)
	if !strings.Contains(out, `>版权所有 © 2026</p>`) {
		t.Errorf("explicit copyright not used:\n%s", out)
	}
}

func testRenderCopyrightThemeDesign(t *testing.T) {
	cfg := baseConfig()
	cfg.ThemeDesign.FooterCopyright = " 主题版权 "
	out := render(t, cfg)
	if !strings.Contains(out, `>主题版权</p>`) {
		t.Errorf("theme design footer_copyright not used:\n%s", out)
	}
}

func testRenderAuthExternal(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.UserAuthExternalURL = "https://member.example.com"
	out := render(t, cfg)

	for _, want := range []string{
		`href="https://member.example.com" target="_blank" rel="noopener noreferrer" data-lang="string_mac_hyzx">会员中心</a>`,
		`href="https://member.example.com" target="_blank" rel="noopener noreferrer" data-lang="string_fav">收藏</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("external member links missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `href="/user/index"`) {
		t.Errorf("internal user link must not render when external URL set:\n%s", out)
	}
}

func testRenderBrandLabelSplit(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.SiteName = "我的长站名站点 - 副标题后缀"
	out := render(t, cfg)
	// " - " split -> "我的长站名站点" (7 chars, under 12) as the lockup label.
	if !strings.Contains(out, `>我的长站名站点</span>`) {
		t.Errorf("brand label not split at ' - ':\n%s", out)
	}
	// The suffix must not leak into the lockup label (it still appears in the
	// brand title attribute and the copyright line, which is correct).
	if strings.Contains(out, `>我的长站名站点 - 副标题后缀</span>`) {
		t.Errorf("brand label must drop the ' - ' suffix:\n%s", out)
	}
}

func testRenderBrandLabelTruncate(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.SiteName = strings.Repeat("长", 15)
	label, lang := BrandLabel(cfg.Context.SiteName)
	if lang != "" {
		t.Fatalf("BrandLabel lang = %q, want empty", lang)
	}
	if got := len([]rune(label)); got != 12 {
		t.Fatalf("BrandLabel len = %d, want 12", got)
	}
	out := render(t, cfg)
	if !strings.Contains(out, `>`+label+`</span>`) {
		t.Errorf("truncated brand label not rendered:\n%s", out)
	}
}

func testRenderInvalidVariant(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.Variant = "bogus"
	out := render(t, cfg)
	if !strings.Contains(out, "pb-site-footer--default") {
		t.Errorf("invalid variant must coerce to default:\n%s", out)
	}
	if strings.Contains(out, "pb-site-footer--bogus") {
		t.Errorf("invalid variant leaked:\n%s", out)
	}
}

func testRenderHideNav(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.ShowNav = boolPtr(false)
	out := render(t, cfg)
	if strings.Contains(out, "pb-site-footer__nav") || strings.Contains(out, "footer_categories") {
		t.Errorf("show_nav=false must hide the nav:\n%s", out)
	}
}

func testRenderHideFriends(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.ShowFriends = boolPtr(false)
	cfg.FriendLinks = []FriendLink{{LinkName: "x", LinkURL: "https://x.example", LinkType: 0}}
	out := render(t, cfg)
	if strings.Contains(out, "pb-site-footer__friends") {
		t.Errorf("show_friends=false must hide friend links:\n%s", out)
	}
}

func testRenderHideLinks(t *testing.T) {
	cfg := baseConfig()
	cfg.Props.ShowLinks = boolPtr(false)
	cfg.ThemeDesign.Footer.Links = []CustomLink{{Text: "关于", URL: "/about"}}
	out := render(t, cfg)
	if strings.Contains(out, "pb-site-footer__custom") {
		t.Errorf("show_links=false must hide custom links:\n%s", out)
	}
}

func testRenderEmptyCustomLink(t *testing.T) {
	cfg := baseConfig()
	cfg.ThemeDesign.Footer.Links = []CustomLink{{Text: "", URL: "/x"}, {Text: " ", URL: "/y"}}
	out := render(t, cfg)
	if strings.Contains(out, "pb-site-footer__custom") {
		t.Errorf("all-empty custom links must not render the section:\n%s", out)
	}
}

func testRenderFriendLinkFiltered(t *testing.T) {
	cfg := baseConfig()
	cfg.FriendLinks = []FriendLink{
		{LinkName: "x", LinkURL: "", LinkType: 0},                                // empty url -> dropped
		{LinkName: "y", LinkURL: "https://y.example", LinkType: 1, LinkLogo: ""}, // type-1 no logo -> dropped
		{LinkName: "", LinkURL: "https://z.example", LinkType: 0},                // no name -> dropped
	}
	out := render(t, cfg)
	if strings.Contains(out, "pb-site-footer__friends") {
		t.Errorf("all-filtered friend links must not render the section:\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := baseConfig()
	cfg.Context.SiteName = `<script>alert("n")</script>`
	cfg.Props.Copyright = `<script>alert("c")</script>`
	cfg.ThemeDesign.Footer.Links = []CustomLink{{Text: `<b>bold</b>`, URL: `" onmouseover="alert(1)`}}
	cfg.FriendLinks = []FriendLink{{LinkName: `<i>x</i>`, LinkURL: `"><script>alert(2)</script>`, LinkType: 0}}
	cfg.Types = []TypeRow{{TypeID: 1, TypeName: `<em>t</em>`, URL: `javascript:alert(3)`}}
	out := render(t, cfg)

	for _, raw := range []string{"<script>", `<onmouseover="alert(1)`} {
		if strings.Contains(out, raw) {
			t.Errorf("untrusted field not escaped (%q present):\n%s", raw, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("site name not HTML-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&lt;b&gt;bold&lt;/b&gt;") {
		t.Errorf("custom link text not HTML-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&lt;i&gt;x&lt;/i&gt;") {
		t.Errorf("friend link name not HTML-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&lt;em&gt;t&lt;/em&gt;") {
		t.Errorf("type name not HTML-escaped:\n%s", out)
	}
}

func testRenderJSHref(t *testing.T) {
	cfg := baseConfig()
	cfg.ThemeDesign.Footer.Links = []CustomLink{{Text: "x", URL: "javascript:alert(1)"}}
	cfg.FriendLinks = []FriendLink{{LinkName: "y", LinkURL: "javascript:alert(2)", LinkType: 0}}
	cfg.Types = []TypeRow{{TypeID: 1, TypeName: "t", URL: "javascript:alert(3)"}}
	out := render(t, cfg)

	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: href not neutralized:\n%s", out)
	}
}

func testValidateInvalidVariant(t *testing.T) {
	if err := (Props{Variant: "foo"}).Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for variant %q", "foo")
	}
}

func testValidateTypeLimit(t *testing.T) {
	if err := (Props{TypeLimit: intPtr(0)}).Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for type_limit 0")
	}
	if err := (Props{TypeLimit: intPtr(-3)}).Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for type_limit -3")
	}
}

func testValidateDefaults(t *testing.T) {
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
	if err := (Props{Variant: "compact", TypeLimit: intPtr(12)}).Validate(); err != nil {
		t.Fatalf("valid props Validate() = %v, want nil", err)
	}
}
