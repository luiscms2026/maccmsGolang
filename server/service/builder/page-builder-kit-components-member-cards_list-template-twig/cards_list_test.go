package cardslisttemplate

import (
	"bytes"
	"strings"
	"testing"
)

func renderString(t *testing.T, ctx Context) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, ctx); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// collapseWS squashes every run of whitespace to a single space and trims, so
// structural comparisons are insensitive to the cosmetic line-wrapping the
// Twig engine would otherwise introduce.
func collapseWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ---- identity / schema ------------------------------------------------------

// TestComponentIdentity asserts the metadata matches the v11 component.json.
func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "cards_list" {
		t.Fatalf("ID = %q, want cards_list", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_cards_list" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("Category/Kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (member block, not a palette block)")
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if m.AssetCSS != "style.css" || m.AssetJS != "script.js" {
		t.Fatalf("Assets = %q/%q, want style.css/script.js", m.AssetCSS, m.AssetJS)
	}
	if m.Path != "page-builder-kit/components/member/cards_list/template.twig" {
		t.Fatalf("Path = %q", m.Path)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("PeerStyles = %v, want empty", m.PeerStyles)
	}
	if len(m.PageTypes) != 1 || m.PageTypes[0] != "member" {
		t.Fatalf("PageTypes = %v, want [member]", m.PageTypes)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("Requires = %v, want empty", m.Requires)
	}
}

// TestSchemaEmpty asserts the block declares no designer props (v11
// component.json "props": {}), and that the returned map is non-nil.
func TestSchemaEmpty(t *testing.T) {
	s := Schema()
	if s == nil {
		t.Fatalf("Schema() returned nil; want an empty non-nil map")
	}
	if len(s) != 0 {
		t.Fatalf("Schema = %v, want empty (cards_list has no designer props)", s)
	}
}

// ---- default / custom context render ----------------------------------------

// TestRenderDefaultContext asserts the default render resolves
// data-api-base="/api.php" and a bare relative <script src> (empty path_tpl).
func TestRenderDefaultContext(t *testing.T) {
	got := renderString(t, Context{})
	for _, want := range []string{
		`data-api-base="/api.php"`,
		`src="page-builder-components/cards_list/script.js" defer`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("default render missing %q\nfull: %s", want, got)
		}
	}
}

// TestRenderCustomContext asserts Path / PathTpl are used verbatim and the API
// base is trimmed, and that v11 defaults do not leak into a custom render.
func TestRenderCustomContext(t *testing.T) {
	got := renderString(t, Context{Path: "/maccms/", PathTpl: "/theme/custom/"})
	for _, want := range []string{
		`data-api-base="maccms/api.php"`,
		`src="/theme/custom/page-builder-components/cards_list/script.js" defer`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("custom render missing %q\nfull: %s", want, got)
		}
	}
	if strings.Contains(got, `data-api-base="/api.php"`) {
		t.Fatalf("custom render leaked default api base: %s", got)
	}
	if strings.Contains(got, `src="page-builder-components/cards_list/script.js"`) {
		t.Fatalf("custom render leaked relative script src: %s", got)
	}
}

// TestRenderAPIPathTrimming asserts the v11 `maccms.path|trim('/') ~ '/api.php'`
// resolution for the full range of base-path shapes.
func TestRenderAPIPathTrimming(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/", "/api.php"},
		{"", "/api.php"},
		{"/maccms", "maccms/api.php"},
		{"maccms/", "maccms/api.php"},
		{"/maccms/", "maccms/api.php"},
		{"//maccms//", "maccms/api.php"},
		{"/sub/dir/", "sub/dir/api.php"},
	}
	for _, c := range cases {
		got := renderString(t, Context{Path: c.path})
		want := `data-api-base="` + c.want + `"`
		if !strings.Contains(got, want) {
			t.Fatalf("path %q: render missing %q\nfull: %s", c.path, want, got)
		}
	}
}

// TestRenderScriptSrcPathTpl asserts the v11 `_tpl ~ script.js` concatenation:
// an empty path_tpl yields a bare relative src (no fallback), a set path_tpl
// yields the themed src.
func TestRenderScriptSrcPathTpl(t *testing.T) {
	// Empty PathTpl -> bare relative src (maccms.path_tpl|default('')).
	got := renderString(t, Context{})
	if !strings.Contains(got, `src="page-builder-components/cards_list/script.js" defer`) {
		t.Fatalf("empty path_tpl must yield bare relative script src:\n%s", got)
	}
	// Trailing-slash path_tpl concatenates without a doubled slash.
	got = renderString(t, Context{PathTpl: "/template/maccms/"})
	if !strings.Contains(got, `src="/template/maccms/page-builder-components/cards_list/script.js" defer`) {
		t.Fatalf("set path_tpl must yield themed script src:\n%s", got)
	}
}

// ---- full structure ---------------------------------------------------------

// TestRenderFullStructure asserts the complete v11 markup structure, in
// document order, with exact class/attribute spellings.
func TestRenderFullStructure(t *testing.T) {
	got := collapseWS(renderString(t, Context{}))
	ordered := []string{
		`<div class="mac-cards" data-component="cards_list" data-mac-user-cards data-api-base="/api.php">`,
		`<header class="member-card__head">`,
		`<h2 class="member-card__title" data-lang="string_user_card">卡密充值</h2>`,
		`</header>`,
		`<form class="mac-cards__form" data-mac-card-form autocomplete="off">`,
		`<label class="mac-cards__field">`,
		`<span data-lang="mall_card_no">卡号</span>`,
		`<input type="text" name="card_no" data-mac-card-no maxlength="64" required data-lang-placeholder="card_number_placeholder" placeholder="请输入卡号">`,
		`</label>`,
		`<label class="mac-cards__field">`,
		`<span data-lang="user_mm">密码</span>`,
		`<input type="text" name="card_pwd" data-mac-card-pwd maxlength="64" required data-lang-placeholder="card_pwd_placeholder" placeholder="请输入卡密">`,
		`</label>`,
		`<button type="submit" class="mac-cards__submit" data-mac-card-submit data-lang="user_tj">提交充值</button>`,
		`</form>`,
		`<h3 class="mac-cards__list-title" data-lang="user_czkjz">充值卡记录</h3>`,
		`<p class="mac-cards-loading muted" data-lang="string_topic_feed_loading">加载中…</p>`,
		`<ul class="order__list clearfix member-rows"></ul>`,
		`<div class="member-page"></div>`,
		`</div>`,
		`<script src="page-builder-components/cards_list/script.js" defer></script>`,
	}
	pos := 0
	for _, want := range ordered {
		idx := strings.Index(got[pos:], want)
		if idx < 0 {
			t.Fatalf("structure missing %q\nfull: %s", want, got)
		}
		pos += idx + len(want)
	}
}

// TestRenderFormFields asserts the redeem form exposes exactly the two required
// inputs (card_no / card_pwd, maxlength=64) plus the submit button, wired for
// the script.js driver hooks.
func TestRenderFormFields(t *testing.T) {
	got := renderString(t, Context{})
	for _, want := range []string{
		`data-mac-card-form`,
		`name="card_no" data-mac-card-no maxlength="64" required`,
		`data-lang-placeholder="card_number_placeholder" placeholder="请输入卡号"`,
		`name="card_pwd" data-mac-card-pwd maxlength="64" required`,
		`data-lang-placeholder="card_pwd_placeholder" placeholder="请输入卡密"`,
		`data-mac-card-submit`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("form missing %q\nfull: %s", want, got)
		}
	}
}

// TestRenderDriverHooks asserts the script.js driver hooks are present: the
// [data-mac-user-cards] root, the list/pager/loading mounts and the empty
// (unfilled) list.
func TestRenderDriverHooks(t *testing.T) {
	got := renderString(t, Context{})
	for _, want := range []string{
		`data-mac-user-cards`,
		`class="mac-cards-loading muted"`,
		`class="order__list clearfix member-rows"`,
		`class="member-page"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("driver hook %q missing\nfull: %s", want, got)
		}
	}
	// The list and pager must be emitted empty (script.js fills them).
	if !strings.Contains(got, `<ul class="order__list clearfix member-rows"></ul>`) {
		t.Fatalf("list must be empty at render:\n%s", got)
	}
	if !strings.Contains(got, `<div class="member-page"></div>`) {
		t.Fatalf("pager must be empty at render:\n%s", got)
	}
}

// TestRenderScriptTagInlined asserts the template DOES inline the script.js
// <script src defer> (unlike notify_bell, whose script is loaded out-of-band),
// exactly once.
func TestRenderScriptTagInlined(t *testing.T) {
	got := renderString(t, Context{})
	if n := strings.Count(got, "<script"); n != 1 {
		t.Fatalf("<script count = %d, want exactly 1:\n%s", n, got)
	}
	if !strings.Contains(got, `<script src="page-builder-components/cards_list/script.js" defer></script>`) {
		t.Fatalf("script tag wrong:\n%s", got)
	}
}

// ---- escaping / negative examples -------------------------------------------

// TestRenderEscapesAttributeValues asserts dynamic context values are escaped
// in attribute context ('&' becomes '&amp;').
func TestRenderEscapesAttributeValues(t *testing.T) {
	got := renderString(t, Context{Path: "/a&b/", PathTpl: "/theme&x/"})
	if !strings.Contains(got, "&amp;") {
		t.Fatalf("expected HTML-escaped ampersand: %s", got)
	}
	if strings.Contains(got, `data-api-base="a&b/api.php"`) {
		t.Fatalf("raw '&' in API base must not survive escaping: %s", got)
	}
	if strings.Contains(got, "theme&x/") {
		t.Fatalf("raw '&' in PathTpl must not survive escaping: %s", got)
	}
}

// TestRenderRejectsDangerousURLScheme asserts the <script src> URL passes the
// html/template URL-scheme filter: a javascript: link cannot be emitted.
func TestRenderRejectsDangerousURLScheme(t *testing.T) {
	got := renderString(t, Context{PathTpl: "javascript:"})
	if strings.Contains(got, "javascript:") {
		t.Fatalf("javascript: URL must be filtered: %s", got)
	}
	if !strings.Contains(got, "ZgotmplZ") {
		t.Fatalf("expected the html/template filtered-URL sentinel: %s", got)
	}
}

// TestRenderNoInjectedTag asserts a crafted Path/PathTpl cannot break out of an
// attribute and inject a raw <script> element or a second script src.
func TestRenderNoInjectedTag(t *testing.T) {
	got := renderString(t, Context{
		Path:    `"/><script>alert(1)</script>`,
		PathTpl: `" onerror="alert(1)`,
	})
	if strings.Count(got, "<script") != 1 {
		t.Fatalf("injection must not add a <script>: %s", got)
	}
	if strings.Contains(got, "alert(1)") && !strings.Contains(got, "&lt;") {
		t.Fatalf("injected markup must be escaped: %s", got)
	}
}

// TestRenderNoTwigArtifacts asserts no Twig/PHP residue survives in the
// Go-native output.
func TestRenderNoTwigArtifacts(t *testing.T) {
	got := renderString(t, Context{})
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?", "<?php", "mac_i18n_key(", "|default", "|trim", "maccms.path"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("output must not contain %q: %s", forbidden, got)
		}
	}
}

// TestRenderDeterministic asserts equal input renders byte-identically across
// repeated calls (no hidden state, no injection surface).
func TestRenderDeterministic(t *testing.T) {
	ctx := Context{Path: "/maccms/", PathTpl: "/theme/a/"}
	first := renderString(t, ctx)
	for i := 0; i < 3; i++ {
		if got := renderString(t, ctx); got != first {
			t.Fatalf("render is not deterministic: call %d differs", i+2)
		}
	}
}
