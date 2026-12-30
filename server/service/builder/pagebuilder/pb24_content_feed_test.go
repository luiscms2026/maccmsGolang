package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	contentfeed "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-content_feed-template-twig"
)

// TestPB24 is the PB24 entry: it locks the content_feed component wiring — the
// page-tree -> typed-props -> HTML chain through the contentfeed dispatcher —
// under stable sub-test names so `go test -run '^TestPB24$'` selects every case
// instead of matching zero tests.
func TestPB24(t *testing.T) {
	t.Run("props_defaults", testContentFeedDefaults)
	t.Run("render_no_refresh_delegates", testContentFeedNoRefresh)
	t.Run("render_refresh_wrapper", testContentFeedRefresh)
	t.Run("type_id_resolution", testContentFeedTypeID)
	t.Run("escaping_bind_and_body", testContentFeedEscaping)
	t.Run("sanitizer_preserves", testContentFeedSanitizerPreserves)
}

// contentFeedChild renders the delegated list kind as a marker.
func contentFeedChild(t *testing.T) contentfeed.ChildRenderer {
	return func(w io.Writer, kind contentfeed.ChildKind, props contentfeed.Props) error {
		t.Helper()
		_, err := io.WriteString(w, string(kind))
		return err
	}
}

func renderContentFeedBlock(t *testing.T, block map[string]any, rt ContentFeedRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderContentFeed(&buf, block, rt); err != nil {
		t.Fatalf("RenderContentFeed: %v", err)
	}
	return buf.String()
}

func testContentFeedDefaults(t *testing.T) {
	// empty block -> bind vod (Normalize), no refresh -> just vod_list child.
	out := renderContentFeedBlock(t, map[string]any{"component": "content_feed"}, ContentFeedRuntime{Child: contentFeedChild(t)})
	if out != "vod_list" {
		t.Fatalf("defaults render = %q, want vod_list", out)
	}
}

func testContentFeedNoRefresh(t *testing.T) {
	block := map[string]any{
		"component": "content_feed",
		"props":     map[string]any{"bind": "art"},
	}
	out := renderContentFeedBlock(t, block, ContentFeedRuntime{Child: contentFeedChild(t)})
	if out != "art_list" {
		t.Fatalf("bind=art render = %q, want art_list", out)
	}
	if strings.Contains(out, "pb-content-feed") {
		t.Fatal("no refresh must not emit the refresh wrapper")
	}
}

func testContentFeedRefresh(t *testing.T) {
	block := map[string]any{
		"component": "content_feed",
		"props":     map[string]any{"bind": "manga", "num": 6, "by": "hits", "type": 5, "refresh": true},
	}
	rt := ContentFeedRuntime{
		Child:     contentFeedChild(t),
		TypeCover: func(id int) *contentfeed.Cover { return &contentfeed.Cover{W: 3, H: 4, Orient: "v"} },
	}
	out := renderContentFeedBlock(t, block, rt)
	for _, want := range []string{
		`class="pb-content-feed"`,
		`data-bind="manga"`,
		`data-num="6"`,
		`data-by="hits"`,
		`data-type-cover="3/4:v"`,
		`data-pb-cf-refresh`,
		`data-lang="content_guess_refresh"`,
		"manga_list",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("refresh render missing %q\nfull: %s", want, out)
		}
	}
}

func testContentFeedTypeID(t *testing.T) {
	// type "current" -> data-type resolves to CurTypeID.
	block := map[string]any{
		"component": "content_feed",
		"props":     map[string]any{"bind": "vod", "refresh": true, "type": "current"},
	}
	out := renderContentFeedBlock(t, block, ContentFeedRuntime{CurTypeID: 9, Child: contentFeedChild(t)})
	if !strings.Contains(out, `data-type="9"`) {
		t.Fatalf("type current must resolve to CurTypeID 9: %s", out)
	}
	// explicit type 5 -> data-type=5.
	block = map[string]any{
		"component": "content_feed",
		"props":     map[string]any{"bind": "vod", "refresh": true, "type": 5},
	}
	out = renderContentFeedBlock(t, block, ContentFeedRuntime{CurTypeID: 9, Child: contentFeedChild(t)})
	if !strings.Contains(out, `data-type="5"`) {
		t.Fatalf("explicit type 5 must resolve to 5: %s", out)
	}
}

func testContentFeedEscaping(t *testing.T) {
	// a hostile bind is coerced to vod (Normalize); the child body is injected
	// verbatim (the delegated list escapes its own output), so no escaping test
	// is meaningful at this level beyond the bind coercion.
	block := map[string]any{
		"component": "content_feed",
		"props":     map[string]any{"bind": `<script>alert(1)</script>`, "refresh": true},
	}
	out := renderContentFeedBlock(t, block, ContentFeedRuntime{Child: contentFeedChild(t)})
	if strings.Contains(out, `<script>`) {
		t.Fatal("hostile bind must not inject markup")
	}
	// the coerced bind renders as the vod child (default).
	if !strings.Contains(out, "vod_list") {
		t.Fatalf("hostile bind must coerce to vod_list: %s", out)
	}
}

func testContentFeedSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "content_feed", "props": {"bind": "vod", "num": 12, "by": "time", "render": "grid", "type": 0}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "content_feed")
	if b == nil {
		t.Fatal("content_feed block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["bind"] != "vod" || props["num"] != 12 || props["by"] != "time" {
		t.Fatalf("sanitized props = %v, want bind vod num 12 by time", props)
	}
}
