package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	friendlinks "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-friend_links-template-twig"
)

// TestPB11 is the PB11 entry: it locks the friend_links component wiring — the
// page-tree -> typed-props -> HTML chain through the friendlinks component —
// under stable sub-test names so `go test -run '^TestPB11$'` selects every
// case instead of matching zero tests.
func TestPB11(t *testing.T) {
	t.Run("props_defaults_and_num_coerce", testFriendLinksProps)
	t.Run("render_links", testFriendLinksRender)
	t.Run("filter_drops_invalid_rows", testFriendLinksFilter)
	t.Run("escaping_name_and_url", testFriendLinksEscaping)
	t.Run("page_tree_find_and_render", testFriendLinksPage)
	t.Run("sanitizer_preserves_friend_links", testFriendLinksSanitizerPreserves)
}

func renderFriendLinksBlock(t *testing.T, block map[string]any, rt FriendLinksRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderFriendLinks(&buf, block, rt); err != nil {
		t.Fatalf("RenderFriendLinks: %v", err)
	}
	return buf.String()
}

func testFriendLinksProps(t *testing.T) {
	// empty block -> num defaults to 50.
	if p := FriendLinksProps(map[string]any{"component": "friend_links"}); p.Num != 50 {
		t.Fatalf("default num = %d, want 50", p.Num)
	}
	// num below 1 coerces to 50 (the template's `< 1 -> 50`).
	if p := FriendLinksProps(map[string]any{"component": "friend_links", "props": map[string]any{"num": 0}}); p.Num != 50 {
		t.Fatalf("num=0 must coerce to 50, got %d", p.Num)
	}
	// a valid num is kept verbatim.
	if p := FriendLinksProps(map[string]any{"component": "friend_links", "props": map[string]any{"num": 10}}); p.Num != 10 {
		t.Fatalf("num=10 must be kept, got %d", p.Num)
	}
}

func testFriendLinksRender(t *testing.T) {
	rt := FriendLinksRuntime{Links: []friendlinks.Link{
		{Name: "站点甲", URL: "https://a.example.com/", Type: 0},
		{Name: "站点乙", URL: "https://b.example.com/", Type: 1, Logo: "https://b.example.com/logo.png"},
	}}
	out := renderFriendLinksBlock(t, map[string]any{"component": "friend_links"}, rt)
	for _, want := range []string{
		`<section class="pb-friend-links" data-component="friend_links">`,
		`<h2 class="pb-friend-links__title" data-lang="string_friend_link">友情链接</h2>`,
		`href="https://a.example.com/"`,
		`href="https://b.example.com/"`,
		`rel="noopener noreferrer" target="_blank"`,
		`pb-friend-links__link--logo`, // the logo link carries the modifier
		`src="https://b.example.com/logo.png"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q\nfull: %s", want, out)
		}
	}
}

func testFriendLinksFilter(t *testing.T) {
	// empty URL drops; type-1 without logo drops; type-0 without name drops.
	rt := FriendLinksRuntime{Links: []friendlinks.Link{
		{Name: "x", URL: "", Type: 0},                        // empty URL
		{Name: "", URL: "https://a.com/", Type: 1, Logo: ""}, // logo link without logo
		{Name: "", URL: "https://b.com/", Type: 0},           // text link without name
		{Name: "保留", URL: "https://c.com/", Type: 0},
	}}
	out := renderFriendLinksBlock(t, map[string]any{"component": "friend_links"}, rt)
	if strings.Count(out, `class="pb-friend-links__item"`) != 1 {
		t.Fatalf("expected 1 kept link, got %d\n%s", strings.Count(out, `class="pb-friend-links__item"`), out)
	}
	if !strings.Contains(out, "保留") {
		t.Fatal("the valid link must be kept")
	}

	// all-dropped feed renders nothing.
	if out := renderFriendLinksBlock(t, map[string]any{"component": "friend_links"}, FriendLinksRuntime{Links: []friendlinks.Link{{Name: "x", URL: "", Type: 0}}}); out != "" {
		t.Fatalf("empty post-filter feed must render nothing, got %q", out)
	}
}

func testFriendLinksEscaping(t *testing.T) {
	rt := FriendLinksRuntime{Links: []friendlinks.Link{
		{Name: `<script>alert(1)</script>`, URL: "javascript:alert(1)", Type: 0},
	}}
	out := renderFriendLinksBlock(t, map[string]any{"component": "friend_links"}, rt)
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
	if strings.Contains(out, "<script>") {
		t.Fatal("link name must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("link name must render as escaped text")
	}
}

func testFriendLinksPage(t *testing.T) {
	page := mustJSON(t, `{
		"template": "index/index",
		"regions": {
			"footer": [{"component": "friend_links", "props": {"num": 8}}]
		}
	}`)
	block := FindFriendLinksBlock(page)
	if block == nil {
		t.Fatal("page has no friend_links block in footer")
	}
	rt := FriendLinksRuntime{Links: []friendlinks.Link{{Name: "友链", URL: "https://f.example.com/", Type: 0}}}
	var buf bytes.Buffer
	found, err := RenderFriendLinksPage(&buf, page, rt)
	if err != nil || !found {
		t.Fatalf("RenderFriendLinksPage = (%v, %v), want (true, nil)", found, err)
	}
	if !strings.Contains(buf.String(), `href="https://f.example.com/"`) {
		t.Fatalf("page render missing link: %s", buf.String())
	}
}

func testFriendLinksSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"footer": [{"component": "friend_links", "props": {"num": 8}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	blocks := regionBlocksOf(asPage(out), "footer")
	if len(blocks) != 1 {
		t.Fatalf("footer blocks = %d, want 1 (friend_links preserved)", len(blocks))
	}
	b, _ := blocks[0].(map[string]any)
	if b["component"] != "friend_links" {
		t.Fatalf("component = %v, want friend_links", b["component"])
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 8 {
		t.Fatalf("sanitized num = %v, want 8", props["num"])
	}
}
