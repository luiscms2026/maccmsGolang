package bottomnav

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("default_items_match_v11", testDefaultItems)
	t.Run("render_positive_defaults", testRenderDefaults)
	t.Run("render_positive_explicit_href", testRenderExplicitHref)
	t.Run("render_positive_icon_derived_from_id", testRenderIconDerived)
	t.Run("render_positive_me_external_url", testRenderMeExternal)
	t.Run("render_positive_module_label_rename", testRenderModuleRename)
	t.Run("render_positive_empty_label_menu", testRenderEmptyLabel)
	t.Run("render_positive_me_label_hyzx", testRenderMeLabelHyzx)
	t.Run("render_positive_custom_id_links_hash", testRenderCustomID)
	t.Run("render_negative_invalid_icon_coerced_home", testRenderInvalidIcon)
	t.Run("render_negative_href_slash_means_default", testRenderHrefSlash)
	t.Run("render_negative_more_than_six_sliced", testRenderSliced)
	t.Run("render_negative_empty_items_use_defaults", testRenderEmptyItems)
	t.Run("render_negative_empty_id_becomes_custom", testRenderEmptyID)
	t.Run("render_negative_escapes_xss", testRenderEscape)
	t.Run("render_negative_javascript_href_neutralized", testRenderJSHref)
	t.Run("validate_negative_rejects_invalid_id", testValidateInvalidID)
	t.Run("validate_negative_rejects_empty_id", testValidateEmptyID)
	t.Run("validate_negative_rejects_unknown_icon", testValidateUnknownIcon)
	t.Run("validate_negative_rejects_too_many_items", testValidateTooMany)
	t.Run("validate_positive_accepts_defaults", testValidateDefaults)
	t.Run("validate_positive_accepts_mixed_case_id", testValidateMixedCaseID)
	t.Run("component_meta_json_matches_component_json", testComponentMetaJSON)
	t.Run("trim_preserves_fullwidth_space", testTrimFullwidth)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func testSchema(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("Schema() = %d entries, want 1", len(s))
	}
	items, ok := s["items"]
	if !ok {
		t.Fatalf("Schema() missing items prop: %v", s)
	}
	if items.Type != "array" || items.Trait != "bottom_nav_items" {
		t.Fatalf("items schema = %+v, want type=array trait=bottom_nav_items", items)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "bottom_nav" {
		t.Fatalf("ID = %q, want bottom_nav", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_bottom_nav" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" || m.StyleMode != "component" {
		t.Fatalf("category/kind/styleMode = %q/%q/%q, want chrome/chrome/component", m.Category, m.Kind, m.StyleMode)
	}
	if m.Palette != false {
		t.Fatalf("palette = %v, want false", m.Palette)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 1 {
		t.Fatalf("meta props = %d, want 1", len(m.Props))
	}
	wantTypes := []string{"home", "list", "detail", "play", "member", "rank", "gbook"}
	if len(m.Context.PageTypes) != len(wantTypes) {
		t.Fatalf("context.pageTypes = %v, want %v", m.Context.PageTypes, wantTypes)
	}
	for i := range wantTypes {
		if m.Context.PageTypes[i] != wantTypes[i] {
			t.Fatalf("context.pageTypes[%d] = %q, want %q", i, m.Context.PageTypes[i], wantTypes[i])
		}
	}
	if len(m.Context.Requires) != 1 || m.Context.Requires[0] != "maccms" {
		t.Fatalf("context.requires = %v, want [maccms]", m.Context.Requires)
	}
}

func testDefaultItems(t *testing.T) {
	items := DefaultItems()
	if len(items) != 5 {
		t.Fatalf("DefaultItems() = %d items, want 5", len(items))
	}
	want := []Item{
		{ID: "home", Label: "首页", Icon: "home"},
		{ID: "video", Label: "视频", Icon: "video"},
		{ID: "novel", Label: "小说", Icon: "book"},
		{ID: "manga", Label: "漫画", Icon: "manga"},
		{ID: "me", Label: "会员", Icon: "user"},
	}
	for i := range want {
		if items[i].ID != want[i].ID || items[i].Label != want[i].Label || items[i].Icon != want[i].Icon || items[i].Href != "" {
			t.Fatalf("DefaultItems()[%d] = %+v, want %+v", i, items[i], want[i])
		}
	}
}

func testRenderDefaults(t *testing.T) {
	out := render(t, DefaultConfig())

	if !strings.Contains(out, `<nav class="pb-bottom-nav" data-component="bottom_nav" data-pb-bottom-nav style="--pb-bnav-n: 5" data-lang-aria-label="string_bottom_nav">`) {
		t.Errorf("wrapper nav missing or wrong count:\n%s", out)
	}
	if got := strings.Count(out, `class="pb-bottom-nav__item"`); got != 5 {
		t.Errorf("item count = %d, want 5:\n%s", got, out)
	}

	// home -> maccms.path "/"
	if !strings.Contains(out, `data-pb-bottom-nav-item="home"`) ||
		!strings.Contains(out, `href="/" data-pb-bottom-nav-item="home"`) {
		t.Errorf("home item wrong:\n%s", out)
	}
	for _, want := range []string{
		`href="/vod/index" data-pb-bottom-nav-item="video"`,
		`href="/art/index" data-pb-bottom-nav-item="novel"`,
		`href="/manga/index" data-pb-bottom-nav-item="manga"`,
		`href="/user/index" data-pb-bottom-nav-item="me"`,
		`data-lang="string_home">首页</span>`,
		`data-lang="string_vod">视频</span>`,
		`data-lang="string_art">小说</span>`,
		`data-lang="string_manga">漫画</span>`,
		`data-lang="string_hy">会员</span>`,
		`pb-bottom-nav__icon--home"`,
		`pb-bottom-nav__icon--video"`,
		`pb-bottom-nav__icon--book"`,
		`pb-bottom-nav__icon--manga"`,
		`pb-bottom-nav__icon--user"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default output missing %q:\n%s", want, out)
		}
	}
	// No item is the "me + external URL" case, so no target=_blank.
	if strings.Contains(out, "target=") {
		t.Errorf("default render must not add target=_blank:\n%s", out)
	}
}

func testRenderExplicitHref(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{
		{ID: "home", Label: "首页", Icon: "home", Href: "/custom-home"},
		{ID: "video", Label: "片库", Icon: "video", Href: "https://example.com/vod"},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `href="/custom-home" data-pb-bottom-nav-item="home"`) {
		t.Errorf("explicit home href not preserved:\n%s", out)
	}
	if !strings.Contains(out, `href="https://example.com/vod" data-pb-bottom-nav-item="video"`) {
		t.Errorf("explicit absolute href not preserved:\n%s", out)
	}
	// 片库 is a designer label -> no lang key is derived.
	if !strings.Contains(out, `data-pb-bottom-nav-item="video"`) {
		t.Errorf("video item missing:\n%s", out)
	}
	if strings.Contains(out, `data-lang="string_vod">片库`) {
		t.Errorf("designer label 片库 must not get a lang key:\n%s", out)
	}
}

func testRenderIconDerived(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{
		{ID: "discover", Label: "发现", Href: "", Icon: ""}, // no icon -> compass
		{ID: "me", Label: "会员", Href: "", Icon: ""},       // no icon -> user
	}
	out := render(t, cfg)

	if !strings.Contains(out, `pb-bottom-nav__icon--compass"`) {
		t.Errorf("discover icon not derived to compass:\n%s", out)
	}
	if !strings.Contains(out, `pb-bottom-nav__icon--user"`) {
		t.Errorf("me icon not derived to user:\n%s", out)
	}
	if !strings.Contains(out, `href="/label/rank" data-pb-bottom-nav-item="discover"`) {
		t.Errorf("discover default href wrong:\n%s", out)
	}
}

func testRenderMeExternal(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Context.UserAuthExternalURL = "https://member.example.com"
	cfg.Props.Items = []Item{{ID: "me", Label: "会员", Href: "", Icon: "user"}}
	out := render(t, cfg)

	if !strings.Contains(out, `href="https://member.example.com" target="_blank" rel="noopener noreferrer" data-pb-bottom-nav-item="me"`) {
		t.Errorf("me external url/target wrong:\n%s", out)
	}
}

func testRenderModuleRename(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ModuleLabels.Art = ModuleLabel{Name: "轻小说", Lang: ""}
	cfg.ModuleLabels.Manga = ModuleLabel{Name: "动漫", Lang: ""}
	out := render(t, cfg)

	if !strings.Contains(out, `data-pb-bottom-nav-item="novel"`) {
		t.Fatalf("novel item missing:\n%s", out)
	}
	// Renamed module -> label follows the new name and no data-lang.
	if !strings.Contains(out, `>轻小说</span>`) {
		t.Errorf("novel label not renamed to 轻小说:\n%s", out)
	}
	if strings.Contains(out, `data-lang="string_art"`) {
		t.Errorf("renamed art module must not keep string_art lang:\n%s", out)
	}
	if !strings.Contains(out, `>动漫</span>`) {
		t.Errorf("manga label not renamed to 动漫:\n%s", out)
	}
	if strings.Contains(out, `data-lang="string_manga"`) {
		t.Errorf("renamed manga module must not keep string_manga lang:\n%s", out)
	}
}

func testRenderEmptyLabel(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{ID: "custom1", Label: "", Href: "", Icon: ""}}
	out := render(t, cfg)

	// empty label -> 菜单 + bottom_nav_menu_label; unknown custom id -> "#".
	if !strings.Contains(out, `href="#" data-pb-bottom-nav-item="custom1"`) {
		t.Errorf("custom id default href wrong:\n%s", out)
	}
	if !strings.Contains(out, `data-lang="bottom_nav_menu_label">菜单</span>`) {
		t.Errorf("empty label not defaulted to 菜单:\n%s", out)
	}
}

func testRenderMeLabelHyzx(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{ID: "me", Label: "会员中心", Href: "", Icon: "user"}}
	out := render(t, cfg)

	// 会员中心 matches the second me pair -> string_mac_hyzx.
	if !strings.Contains(out, `data-lang="string_mac_hyzx">会员中心</span>`) {
		t.Errorf("会员中心 must map to string_mac_hyzx:\n%s", out)
	}
	if strings.Contains(out, `data-lang="string_hy"`) {
		t.Errorf("会员中心 must not map to string_hy:\n%s", out)
	}
}

func testRenderCustomID(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{ID: "custom-xyz", Label: "自定义", Href: "", Icon: "grid"}}
	out := render(t, cfg)

	if !strings.Contains(out, `href="#" data-pb-bottom-nav-item="custom-xyz"`) {
		t.Errorf("custom id must link to #:\n%s", out)
	}
	if !strings.Contains(out, `pb-bottom-nav__icon--grid"`) {
		t.Errorf("explicit grid icon not kept:\n%s", out)
	}
	// designer label 自定义 -> no lang key.
	if strings.Contains(out, `data-lang="`) {
		t.Errorf("custom designer label must not attach data-lang:\n%s", out)
	}
}

func testRenderInvalidIcon(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{ID: "home", Label: "首页", Href: "", Icon: "not-an-icon"}}
	out := render(t, cfg)

	if !strings.Contains(out, `pb-bottom-nav__icon--home"`) {
		t.Errorf("invalid icon not coerced to home:\n%s", out)
	}
	if strings.Contains(out, `not-an-icon`) {
		t.Errorf("invalid icon leaked into output:\n%s", out)
	}
}

func testRenderHrefSlash(t *testing.T) {
	cfg := DefaultConfig()
	// href "/" means "use the id's default route".
	cfg.Props.Items = []Item{{ID: "video", Label: "视频", Href: "/", Icon: "video"}}
	out := render(t, cfg)

	if !strings.Contains(out, `href="/vod/index" data-pb-bottom-nav-item="video"`) {
		t.Errorf("href / must resolve to the video default route:\n%s", out)
	}
}

func testRenderSliced(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = make([]Item, 8)
	for i := range cfg.Props.Items {
		cfg.Props.Items[i] = Item{ID: "custom" + string(rune('a'+i)), Label: "项", Href: "", Icon: "home"}
	}
	out := render(t, cfg)

	if !strings.Contains(out, `style="--pb-bnav-n: 6"`) {
		t.Errorf("count must clamp to 6:\n%s", out)
	}
	if got := strings.Count(out, `class="pb-bottom-nav__item"`); got != 6 {
		t.Errorf("item count = %d, want 6 (sliced):\n%s", got, out)
	}
	if strings.Contains(out, `data-pb-bottom-nav-item="customg"`) || strings.Contains(out, `data-pb-bottom-nav-item="customh"`) {
		t.Errorf("items beyond the 6th must be dropped:\n%s", out)
	}
}

func testRenderEmptyItems(t *testing.T) {
	out := render(t, Config{})

	if !strings.Contains(out, `style="--pb-bnav-n: 5"`) {
		t.Errorf("empty config must fall back to 5 defaults:\n%s", out)
	}
	if !strings.Contains(out, `data-pb-bottom-nav-item="home"`) ||
		!strings.Contains(out, `data-pb-bottom-nav-item="me"`) {
		t.Errorf("empty config must render the default items:\n%s", out)
	}
}

func testRenderEmptyID(t *testing.T) {
	// The template maps an empty id to "custom" (lenient); the sanitizer drops
	// such rows (Validate rejects them). Render reproduces the template.
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{ID: "", Label: "菜单", Href: "", Icon: "home"}}
	out := render(t, cfg)

	if !strings.Contains(out, `href="#" data-pb-bottom-nav-item="custom"`) {
		t.Errorf("empty id must render as custom:\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{
		ID:    `home" onmouseover="alert(1)`,
		Label: `<script>alert("x")</script>`,
		Href:  `"><script>alert(2)</script>`,
		Icon:  "home",
	}}
	out := render(t, cfg)

	// No executable markup may appear unescaped: a raw <script> tag, or a raw
	// `onmouseover="..."` attribute boundary (the id's quote must be escaped).
	for _, raw := range []string{"<script>", `onmouseover="alert(1)"`} {
		if strings.Contains(out, raw) {
			t.Errorf("untrusted field not escaped (%q present):\n%s", raw, out)
		}
	}
	// The label is HTML-escaped and the id's quote is attribute-escaped.
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("label not HTML-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&#34;") {
		t.Errorf("id quote not attribute-escaped:\n%s", out)
	}
}

func testRenderJSHref(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Props.Items = []Item{{ID: "home", Label: "首页", Href: "javascript:alert(1)", Icon: "home"}}
	out := render(t, cfg)

	if strings.Contains(out, "javascript:") {
		t.Errorf("javascript: href not neutralized:\n%s", out)
	}
}

func testValidateInvalidID(t *testing.T) {
	p := Props{Items: []Item{{ID: `<script>`, Label: "x", Icon: "home"}}}
	if err := p.Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for id %q", p.Items[0].ID)
	}
}

func testValidateEmptyID(t *testing.T) {
	p := Props{Items: []Item{{ID: "  ", Label: "x", Icon: "home"}}}
	if err := p.Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for blank id")
	}
}

func testValidateUnknownIcon(t *testing.T) {
	p := Props{Items: []Item{{ID: "home", Label: "x", Icon: "zzz"}}}
	if err := p.Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for unknown icon")
	}
}

func testValidateTooMany(t *testing.T) {
	items := make([]Item, 7)
	for i := range items {
		items[i] = Item{ID: "a", Label: "x", Icon: "home"}
	}
	if err := (Props{Items: items}).Validate(); err == nil {
		t.Fatalf("Validate() = nil, want error for 7 items")
	}
}

func testValidateDefaults(t *testing.T) {
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidateMixedCaseID(t *testing.T) {
	// v11 sanitizer regex is /^[a-z0-9_-]+$/i (case-insensitive), so ids like
	// "Home", "A1" and "FOO_bar" are legal and must pass Validate.
	for _, id := range []string{"Home", "A1", "FOO_bar", "aBc-9_X"} {
		p := Props{Items: []Item{{ID: id, Label: "x", Icon: "home"}}}
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%q) = %v, want nil (case-insensitive)", id, err)
		}
	}
}

func testComponentMetaJSON(t *testing.T) {
	b, err := json.Marshal(Component())
	if err != nil {
		t.Fatalf("json.Marshal(Component()): %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if v, ok := got["styleMode"].(string); !ok || v != "component" {
		t.Errorf("styleMode = %#v, want \"component\"", got["styleMode"])
	}
	if _, ok := got["style_mode"]; ok {
		t.Errorf("must not emit snake_case style_mode key: %s", b)
	}
	if v, ok := got["palette"].(bool); !ok || v != false {
		t.Errorf("palette = %#v, want false", got["palette"])
	}
	ctx, ok := got["context"].(map[string]any)
	if !ok {
		t.Fatalf("context missing or wrong type: %s", b)
	}
	pt, ok := ctx["pageTypes"].([]any)
	if !ok || len(pt) != 7 {
		t.Errorf("context.pageTypes = %#v, want 7 entries", ctx["pageTypes"])
	}
	req, ok := ctx["requires"].([]any)
	if !ok || len(req) != 1 || req[0] != "maccms" {
		t.Errorf("context.requires = %#v, want [maccms]", ctx["requires"])
	}
}

func testTrimFullwidth(t *testing.T) {
	// PHP trim() default (" \t\n\r\0\x0B") does not strip U+3000; a full-width
	// space in a designer label must be preserved to match v11.
	if got := trim("　首页"); got != "　首页" {
		t.Errorf("trim(U+3000 label) = %q, want unchanged", got)
	}
	if got := trim(" 首页\t"); got != "首页" {
		t.Errorf("trim(ascii whitespace) = %q, want 首页", got)
	}
}
