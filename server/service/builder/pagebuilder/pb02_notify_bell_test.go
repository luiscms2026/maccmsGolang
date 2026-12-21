package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB02 is the PB02 entry: it locks the notify_bell component wiring — the
// render entry (login-gated, per site_header_bar.twig:117), the sanitizer's
// publish-preserving registration, and the inline icon — under stable sub-test
// names so `go test -run '^TestPB02$'` selects every case instead of matching
// zero tests.
func TestPB02(t *testing.T) {
	t.Run("render_logged_out_is_empty", testNotifyBellLoggedOutEmpty)
	t.Run("render_logged_in_defaults", testNotifyBellLoggedInDefaults)
	t.Run("render_custom_context", testNotifyBellCustomContext)
	t.Run("render_escapes_and_filters_url", testNotifyBellEscapes)
	t.Run("icon_inlined_not_img", testNotifyBellIconInline)
	t.Run("sanitizer_preserves_notify_bell_block", testNotifyBellSanitizerPreserves)
}

func renderNotifyBell(t *testing.T, rt NotifyBellRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderNotifyBell(&buf, rt); err != nil {
		t.Fatalf("RenderNotifyBell: %v", err)
	}
	return buf.String()
}

func testNotifyBellLoggedOutEmpty(t *testing.T) {
	// v11 site_header_bar.twig:117 gates the bell on {% if user.user_id %};
	// an anonymous request must render no bell chrome.
	out := renderNotifyBell(t, NotifyBellRuntime{LoggedIn: false})
	if out != "" {
		t.Fatalf("logged-out render wrote %q, want empty", out)
	}
}

func testNotifyBellLoggedInDefaults(t *testing.T) {
	out := renderNotifyBell(t, NotifyBellRuntime{LoggedIn: true})
	for _, want := range []string{
		`href="/template/_shared/starter/page-builder-components/notify_bell/style.css"`,
		`<div class="mac-notify-bell hd-notify" data-component="notify_bell" data-mac-notify-bell>`,
		`class="mac-notify-bell__btn hd-notify__btn"`,
		`data-lang-aria-label="notify_bell_aria"`,
		`href="/user/notify"`,
		`data-lang="notify_title"`,
		`data-lang="notify_view_all"`,
		`data-lang="notify_empty"`,
		`class="mac-notify-bell__badge" hidden`,
		`class="mac-notify-bell__dropdown" hidden`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("logged-in default render missing %q\nfull: %s", want, out)
		}
	}
	// No <script>: script.js is loaded out-of-band by the page shell.
	if strings.Contains(out, "<script") {
		t.Fatalf("template must not inline script.js: %s", out)
	}
}

func testNotifyBellCustomContext(t *testing.T) {
	out := renderNotifyBell(t, NotifyBellRuntime{
		LoggedIn:  true,
		PathTpl:   "/theme/custom/",
		NotifyURL: "/member/notify",
	})
	if !strings.Contains(out, `href="/theme/custom/page-builder-components/notify_bell/style.css"`) {
		t.Fatal("custom PathTpl not used for the stylesheet link")
	}
	if !strings.Contains(out, `href="/member/notify"`) {
		t.Fatal("custom NotifyURL not used for the notify-center link")
	}
	if strings.Contains(out, "/template/_shared/starter/") {
		t.Fatal("default PathTpl leaked into a custom render")
	}
}

func testNotifyBellEscapes(t *testing.T) {
	// javascript: URL is filtered by html/template's URL-scheme guard.
	got := renderNotifyBell(t, NotifyBellRuntime{LoggedIn: true, NotifyURL: "javascript:alert(1)"})
	if strings.Contains(got, "javascript:") {
		t.Fatalf("javascript: URL must be filtered: %s", got)
	}
	// a crafted URL cannot break out of the attribute and inject a <script>.
	injected := renderNotifyBell(t, NotifyBellRuntime{LoggedIn: true, NotifyURL: `"</a><script>alert(1)</script>`})
	if strings.Contains(injected, "<script>") {
		t.Fatalf("injected <script> must not be emitted: %s", injected)
	}
}

func testNotifyBellIconInline(t *testing.T) {
	// The template inlines the bell icon (mode "inline"), never an <img>.
	out := renderNotifyBell(t, NotifyBellRuntime{LoggedIn: true})
	if !strings.Contains(out, "<svg") || !strings.Contains(out, "</svg>") {
		t.Fatalf("bell icon must render an inline <svg>: %s", out)
	}
	for _, forbidden := range []string{"<img", "ts-icon--img", "ts-icon--current"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("mode=inline must not emit %q: %s", forbidden, out)
		}
	}
	// Both bell glyph paths (bowl + clapper) are present in the markup.
	for _, d := range []string{
		"M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9",
		"M10.3 21a1.94 1.94 0 0 0 3.4 0",
	} {
		if !strings.Contains(out, `d="`+d+`"`) {
			t.Fatalf("bell markup missing path d=%q", d)
		}
	}

	// The wired icon renderer emits the same inline glyph through pagebuilder.
	var buf bytes.Buffer
	if err := RenderNotifyBellIcon(&buf); err != nil {
		t.Fatalf("RenderNotifyBellIcon: %v", err)
	}
	icon := buf.String()
	if !strings.Contains(icon, `viewBox="0 0 24 24"`) || !strings.Contains(icon, "M10.3 21a1.94 1.94 0 0 0 3.4 0") {
		t.Fatalf("RenderNotifyBellIcon produced a wrong fragment: %s", icon)
	}
}

func testNotifyBellSanitizerPreserves(t *testing.T) {
	// notify_bell is whitelisted (kitdata.go knownComponentIDs) with an empty
	// props schema (componentSchemas["notify_bell"] == {}): a notify_bell block
	// must round-trip the sanitizer/publish path with its empty props intact.
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"site_header": [{"component": "notify_bell", "props": {}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)

	blocks := regionBlocksOf(asPage(out), "site_header")
	if len(blocks) != 1 {
		t.Fatalf("site_header blocks = %d, want 1 (notify_bell preserved)", len(blocks))
	}
	b, _ := blocks[0].(map[string]any)
	if b["component"] != "notify_bell" {
		t.Fatalf("component = %v, want notify_bell", b["component"])
	}
	if id, _ := b["id"].(string); id == "" || !strings.HasPrefix(id, "notify_bell_") {
		t.Fatalf("sanitized id = %v, want notify_bell_<sha8>", b["id"])
	}
	props, _ := b["props"].(map[string]any)
	if props == nil {
		t.Fatal("sanitized props = nil, want an empty map")
	}
	if len(props) != 0 {
		t.Fatalf("sanitized props = %v, want empty (no designer props)", props)
	}
}
