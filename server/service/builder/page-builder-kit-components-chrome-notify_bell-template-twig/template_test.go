package notifybelltemplate

import (
	"bytes"
	"strings"
	"testing"
)

// v11Paths are the two <path> d attributes of the inline icon-bell glyph, in
// document order (bell bowl, then clapper), transcribed verbatim from the v11
// page-builder-kit/components/chrome/notify_bell/icons/icon-bell.inline.twig
// (read-only reference).
var v11Paths = []string{
	"M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9",
	"M10.3 21a1.94 1.94 0 0 0 3.4 0",
}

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
// Twig engine would otherwise introduce around the shared component_icon.twig
// wrapper.
func collapseWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestRenderDefaultContext asserts the default render matches the v11
// template.twig expansion with the v11 fallback path_tpl and mac_url defaults
// (empty Context → "/template/_shared/starter/" and "/user/notify").
func TestRenderDefaultContext(t *testing.T) {
	got := renderString(t, Context{})
	for _, want := range []string{
		`href="/template/_shared/starter/page-builder-components/notify_bell/style.css"`,
		`href="/user/notify"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("default render missing %q\nfull: %s", want, got)
		}
	}
}

// TestRenderCustomContext asserts PathTpl and NotifyURL are used verbatim when
// supplied.
func TestRenderCustomContext(t *testing.T) {
	got := renderString(t, Context{
		PathTpl:   "/theme/custom/",
		NotifyURL: "/member/notify",
	})
	for _, want := range []string{
		`href="/theme/custom/page-builder-components/notify_bell/style.css"`,
		`href="/member/notify"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("custom render missing %q\nfull: %s", want, got)
		}
	}
	// The v11 defaults must not leak into a custom render.
	if strings.Contains(got, "/template/_shared/starter/") {
		t.Fatalf("custom render leaked default path_tpl: %s", got)
	}
}

// TestRenderFullStructure asserts the complete v11 markup structure, in
// document order, with exact class/attribute spellings.
func TestRenderFullStructure(t *testing.T) {
	got := collapseWS(renderString(t, Context{}))
	ordered := []string{
		// stylesheet link (void element, no closing tag)
		`<link rel="stylesheet" href="/template/_shared/starter/page-builder-components/notify_bell/style.css">`,
		// chrome root: script.js driver hook [data-mac-notify-bell]
		`<div class="mac-notify-bell hd-notify" data-component="notify_bell" data-mac-notify-bell>`,
		// trigger button with i18n aria label + menu semantics
		`<button type="button" class="mac-notify-bell__btn hd-notify__btn" aria-label="消息" data-lang-aria-label="notify_bell_aria" aria-haspopup="menu" aria-expanded="false">`,
		// icon wrapper (component_icon.twig, mode=inline, no label → aria-hidden)
		`<span class="ts-icon ts-icon--inline ts-icon--icon-bell hd-notify__ico" aria-hidden="true">`,
		// the inline bell glyph
		`<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">`,
		`<path d="` + v11Paths[0] + `"/>`,
		`<path d="` + v11Paths[1] + `"/>`,
		`</svg>`,
		`</span>`,
		`<span class="mac-notify-bell__badge" hidden></span>`,
		`</button>`,
		// hidden dropdown
		`<div class="mac-notify-bell__dropdown" hidden>`,
		`<div class="mac-notify-bell__head">`,
		`<span data-lang="notify_title">消息中心</span>`,
		`<a class="mac-notify-bell__all" href="/user/notify" data-lang="notify_view_all">查看全部</a>`,
		`</div>`,
		`<div class="mac-notify-bell__list"></div>`,
		`<div class="mac-notify-bell__empty" hidden data-lang="notify_empty">暂无消息</div>`,
		`</div>`,
		`</div>`,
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

// TestRenderIconInlineAndNotImg asserts the icon is rendered inline (mode
// "inline"): an SVG body inside the ts-icon span, never an <img>/<use>.
func TestRenderIconInlineAndNotImg(t *testing.T) {
	got := renderString(t, Context{})
	if !strings.Contains(got, "<svg") || !strings.Contains(got, "</svg>") {
		t.Fatalf("inline icon must render an <svg> body: %s", got)
	}
	for _, forbidden := range []string{"<img", "<use", "ts-icon--img", "ts-icon--current"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("mode=inline must not emit %q: %s", forbidden, got)
		}
	}
	// The icon svg must carry the bell glyph paths verbatim.
	for i, d := range v11Paths {
		if !strings.Contains(got, `d="`+d+`"`) {
			t.Fatalf("path[%d] d=%q missing from render", i, d)
		}
	}
}

// TestRenderBadgeAndDropdownHidden asserts the badge and dropdown start
// hidden (script.js reveals them at runtime).
func TestRenderBadgeAndDropdownHidden(t *testing.T) {
	got := renderString(t, Context{})
	if !strings.Contains(got, `class="mac-notify-bell__badge" hidden`) {
		t.Fatalf("badge must carry hidden attribute: %s", got)
	}
	if !strings.Contains(got, `class="mac-notify-bell__dropdown" hidden`) {
		t.Fatalf("dropdown must carry hidden attribute: %s", got)
	}
	if !strings.Contains(got, `class="mac-notify-bell__empty" hidden data-lang="notify_empty"`) {
		t.Fatalf("empty state must carry hidden attribute: %s", got)
	}
}

// TestRenderNoScriptTag asserts the template never inlines script.js: the
// [data-mac-notify-bell] behavior is loaded out-of-band by the page shell, so
// the block markup contains no <script>.
func TestRenderNoScriptTag(t *testing.T) {
	if got := renderString(t, Context{}); strings.Contains(got, "<script") {
		t.Fatalf("template must not inline a <script>: %s", got)
	}
}

// TestRenderEscapesAttributeValues asserts dynamic context values are escaped
// in attribute context ('&' becomes '&amp;').
func TestRenderEscapesAttributeValues(t *testing.T) {
	got := renderString(t, Context{
		NotifyURL: "/user/notify?a=1&b=2",
		PathTpl:   "/theme/custom&x/",
	})
	if !strings.Contains(got, "&amp;") {
		t.Fatalf("expected HTML-escaped ampersand: %s", got)
	}
	if strings.Contains(got, "?a=1&b=") {
		t.Fatalf("raw '&' must not survive escaping: %s", got)
	}
	if strings.Contains(got, "custom&x/") {
		t.Fatalf("raw '&' in PathTpl must not survive escaping: %s", got)
	}
}

// TestRenderRejectsDangerousURLScheme asserts the href URL passes the
// html/template URL-scheme filter: a javascript: link cannot be emitted.
func TestRenderRejectsDangerousURLScheme(t *testing.T) {
	got := renderString(t, Context{NotifyURL: "javascript:alert(1)"})
	if strings.Contains(got, "javascript:") {
		t.Fatalf("javascript: URL must be filtered: %s", got)
	}
	if !strings.Contains(got, "ZgotmplZ") {
		t.Fatalf("expected the html/template filtered-URL sentinel: %s", got)
	}
}

// TestRenderNoInjectedTag asserts a crafted NotifyURL cannot break out of the
// attribute and inject a raw <script> element.
func TestRenderNoInjectedTag(t *testing.T) {
	got := renderString(t, Context{NotifyURL: `"</a><script>alert(1)</script>`})
	if strings.Contains(got, "<script>") {
		t.Fatalf("injected <script> must not be emitted: %s", got)
	}
}

// TestRenderNoTwigArtifacts asserts no Twig/PHP residue survives in the
// Go-native output.
func TestRenderNoTwigArtifacts(t *testing.T) {
	got := renderString(t, Context{})
	for _, forbidden := range []string{"{%", "{{", "{% include", "<?php", "mac_url(", "maccms.path_tpl"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("output must not contain %q: %s", forbidden, got)
		}
	}
}

// TestRenderDeterministic asserts equal input renders byte-identically across
// repeated calls (no hidden state, no injection surface).
func TestRenderDeterministic(t *testing.T) {
	ctx := Context{PathTpl: "/theme/a/", NotifyURL: "/user/notify"}
	first := renderString(t, ctx)
	for i := 0; i < 3; i++ {
		if got := renderString(t, ctx); got != first {
			t.Fatalf("render is not deterministic: call %d differs", i+2)
		}
	}
}

// TestComponentIdentity asserts the metadata matches the v11 component.json.
func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "notify_bell" {
		t.Fatalf("ID = %q, want notify_bell", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_notify_bell" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "chrome" || m.Kind != "chrome" {
		t.Fatalf("Category/Kind = %q/%q, want chrome/chrome", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("Palette = true, want false (chrome block, not a palette block)")
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if m.AssetCSS != "style.css" || m.AssetJS != "script.js" {
		t.Fatalf("Assets = %q/%q, want style.css/script.js", m.AssetCSS, m.AssetJS)
	}
	if m.Path != "page-builder-kit/components/chrome/notify_bell/template.twig" {
		t.Fatalf("Path = %q", m.Path)
	}
	if len(m.PageTypes) != 5 {
		t.Fatalf("PageTypes = %v, want the 5 v11 pageTypes", m.PageTypes)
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
		t.Fatalf("Schema = %v, want empty (notify_bell has no designer props)", s)
	}
}
