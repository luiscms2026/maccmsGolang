package pagebuilder

import (
	"bytes"
	"html/template"
	"io"
	"strings"
	"testing"

	commentfeed "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-comment_feed-template-twig"
)

// TestPB43 is the PB43 entry: it locks the comment_feed component wiring — the
// page-tree -> typed-props -> HTML chain through the commentfeed component —
// under stable sub-test names so `go test -run '^TestPB43$'` selects every case
// instead of matching zero tests.
func TestPB43(t *testing.T) {
	t.Run("props_defaults", testCommentFeedDefaults)
	t.Run("render_items", testCommentFeedItems)
	t.Run("empty_list", testCommentFeedEmpty)
	t.Run("escaping_name", testCommentFeedEscaping)
	t.Run("sanitizer_preserves", testCommentFeedSanitizerPreserves)
}

func renderCommentFeedBlock(t *testing.T, block map[string]any, rt CommentFeedRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderCommentFeed(&buf, block, rt); err != nil {
		t.Fatalf("RenderCommentFeed: %v", err)
	}
	return buf.String()
}

func testCommentFeedDefaults(t *testing.T) {
	rt := CommentFeedRuntime{Items: []commentfeed.Comment{{Name: "用户甲"}}}
	out := renderCommentFeedBlock(t, map[string]any{"component": "comment_feed"}, rt)
	if !strings.Contains(out, `data-component="comment_feed"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
	if !strings.Contains(out, "用户甲") {
		t.Fatalf("defaults: missing comment: %s", out)
	}
}

func testCommentFeedItems(t *testing.T) {
	rt := CommentFeedRuntime{
		Items: []commentfeed.Comment{{Name: "用户甲", Content: "评论1"}, {Name: "", Content: "评论2"}},
		EmReplace: func(c string) template.HTML {
			return template.HTML("<span>" + template.HTMLEscapeString(c) + "</span>")
		},
	}
	out := renderCommentFeedBlock(t, map[string]any{"component": "comment_feed"}, rt)
	if !strings.Contains(out, "评论1") || !strings.Contains(out, "评论2") {
		t.Fatalf("comments missing: %s", out)
	}
	// empty name -> 匿名.
	if !strings.Contains(out, `data-lang="pb_anonymous"`) {
		t.Fatal("anonymous fallback missing")
	}
}

func testCommentFeedEmpty(t *testing.T) {
	rt := CommentFeedRuntime{Empty: func(w io.Writer) error { _, err := io.WriteString(w, "<empty/>"); return err }}
	out := renderCommentFeedBlock(t, map[string]any{"component": "comment_feed"}, rt)
	if !strings.Contains(out, "<empty/>") {
		t.Fatalf("empty state missing: %s", out)
	}
}

func testCommentFeedEscaping(t *testing.T) {
	rt := CommentFeedRuntime{Items: []commentfeed.Comment{{Name: `<script>alert(1)</script>`}}}
	out := renderCommentFeedBlock(t, map[string]any{"component": "comment_feed"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
}

func testCommentFeedSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "gbook/index",
		"regions": {
			"content": [{"component": "comment_feed", "props": {"num": 20, "paging": true, "pageurl": "comment/index"}}]
		}
	}`)
	out := s.SanitizePbPage("gbook/index", page)
	b := blockByComponent(asPage(out), "content", "comment_feed")
	if b == nil {
		t.Fatal("comment_feed block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 20 || props["paging"] != true || props["pageurl"] != "comment/index" {
		t.Fatalf("sanitized props = %v, want num 20 paging true pageurl comment/index", props)
	}
}
