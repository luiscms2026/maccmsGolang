package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	topicdetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-topic_detail-template-twig"
)

// TestPB36 is the PB36 entry: it locks the topic_detail component wiring — the
// page-tree -> typed-props -> HTML chain through the topicdetail component —
// under stable sub-test names so `go test -run '^TestPB36$'` selects every case
// instead of matching zero tests.
func TestPB36(t *testing.T) {
	t.Run("props_defaults", testTopicDetailDefaults)
	t.Run("topic_zero_renders_nothing", testTopicDetailZero)
	t.Run("render_topic_header", testTopicDetailHeader)
	t.Run("intro_panel", testTopicDetailIntro)
	t.Run("vod_cards_render", testTopicDetailCards)
	t.Run("escaping_name", testTopicDetailEscaping)
	t.Run("sanitizer_preserves", testTopicDetailSanitizerPreserves)
}

func renderTopicDetailBlock(t *testing.T, block map[string]any, rt TopicDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderTopicDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderTopicDetail: %v", err)
	}
	return buf.String()
}

func topicDetailContext() topicdetail.Context {
	return topicdetail.Context{
		TopicID:      4,
		TopicName:    "专题甲",
		TopicSub:     "副标题",
		TopicContent: "<p>介绍</p>",
		TopicHits:    100,
		VodList:      []any{map[string]any{"vod_id": 1}},
	}
}

func testTopicDetailDefaults(t *testing.T) {
	rt := TopicDetailRuntime{Context: topicDetailContext()}
	out := renderTopicDetailBlock(t, map[string]any{"component": "topic_detail"}, rt)
	if !strings.Contains(out, `data-component="topic_detail"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
	// default vod_title 专题影片.
	if !strings.Contains(out, "专题影片") {
		t.Fatal("default vod_title 专题影片 missing")
	}
}

func testTopicDetailZero(t *testing.T) {
	rt := TopicDetailRuntime{Context: topicdetail.Context{TopicID: 0}}
	if out := renderTopicDetailBlock(t, map[string]any{"component": "topic_detail"}, rt); out != "" {
		t.Fatalf("topic id 0 must render nothing, got %q", out)
	}
}

func testTopicDetailHeader(t *testing.T) {
	rt := TopicDetailRuntime{Context: topicDetailContext()}
	out := renderTopicDetailBlock(t, map[string]any{"component": "topic_detail"}, rt)
	for _, want := range []string{
		"专题甲",
		"副标题",
		`href="/topic"`, // 专题 breadcrumb
		`data-lang="string_hits"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("header missing %q\nfull: %s", want, out)
		}
	}
}

func testTopicDetailIntro(t *testing.T) {
	rt := TopicDetailRuntime{Context: topicDetailContext()}
	out := renderTopicDetailBlock(t, map[string]any{"component": "topic_detail"}, rt)
	if !strings.Contains(out, `<p>介绍</p>`) {
		t.Fatal("intro content must be emitted verbatim")
	}
	block := map[string]any{"component": "topic_detail", "props": map[string]any{"show_intro": false}}
	out = renderTopicDetailBlock(t, block, rt)
	if strings.Contains(out, "介绍") {
		t.Fatal("show_intro=false must hide the intro")
	}
}

func testTopicDetailCards(t *testing.T) {
	rt := TopicDetailRuntime{
		Context: topicDetailContext(),
		Card: func(w io.Writer, item any) error {
			m := item.(map[string]any)
			_, err := io.WriteString(w, "card-"+stringOf(m["vod_id"]))
			return err
		},
	}
	out := renderTopicDetailBlock(t, map[string]any{"component": "topic_detail"}, rt)
	if !strings.Contains(out, "card-1") {
		t.Fatalf("vod card missing: %s", out)
	}
}

func testTopicDetailEscaping(t *testing.T) {
	ctx := topicDetailContext()
	ctx.TopicName = `<script>alert(1)</script>`
	rt := TopicDetailRuntime{Context: ctx}
	out := renderTopicDetailBlock(t, map[string]any{"component": "topic_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("topic name must be HTML-escaped")
	}
}

func testTopicDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "topic/detail",
		"regions": {
			"content": [{"component": "topic_detail", "props": {"show_intro": true, "num": 24, "vod_title": "专题影片", "vod_sort_default": "hits"}}]
		}
	}`)
	out := s.SanitizePbPage("topic/detail", page)
	b := blockByComponent(asPage(out), "content", "topic_detail")
	if b == nil {
		t.Fatal("topic_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_intro"] != true || props["num"] != 24 || props["vod_sort_default"] != "hits" {
		t.Fatalf("sanitized props = %v, want show_intro true num 24 vod_sort_default hits", props)
	}
}
