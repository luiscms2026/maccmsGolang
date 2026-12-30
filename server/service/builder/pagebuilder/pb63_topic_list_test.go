package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	topiclist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-topic_list-template-twig"
)

// TestPB63 is the PB63 entry: it locks the topic_list component wiring — the
// page-tree -> typed-props -> HTML chain through the topiclist component — under
// stable sub-test names so `go test -run '^TestPB63$'` selects every case
// instead of matching zero tests.
func TestPB63(t *testing.T) {
	t.Run("props_defaults", testTopicListProps)
	t.Run("render_grid", testTopicListRender)
	t.Run("empty_no_grid", testTopicListEmpty)
	t.Run("sanitizer_preserves", testTopicListSanitizerPreserves)
}

func renderTopicListBlock(t *testing.T, block map[string]any, rt TopicListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderTopicList(&buf, block, rt); err != nil {
		t.Fatalf("RenderTopicList: %v", err)
	}
	return buf.String()
}

func testTopicListProps(t *testing.T) {
	block := map[string]any{"component": "topic_list", "props": map[string]any{"num": 12, "by": "hits_week", "card": "poster-v"}}
	p := TopicListProps(block)
	if p.Num != 12 || p.By != "hits_week" || p.Card != "poster-v" {
		t.Fatalf("props = %+v, want num 12 by hits_week card poster-v", p)
	}
	// absent props -> defaults (num 8, by hits, card poster-h).
	if p := TopicListProps(map[string]any{"component": "topic_list"}); p.Num != 8 || p.By != "hits" || p.Card != "poster-h" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testTopicListRender(t *testing.T) {
	rt := TopicListRuntime{
		Items:        []topiclist.Item{1},
		CoverClasses: func(p topiclist.Props) string { return "pb-cover" },
		Card: func(w io.Writer, it topiclist.Item) error {
			_, err := w.Write([]byte("<card>"))
			return err
		},
		Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
			_, err := w.Write([]byte("<footer>"))
			return err
		},
	}
	block := map[string]any{"component": "topic_list", "props": map[string]any{"num": 8}}
	out := renderTopicListBlock(t, block, rt)
	if !strings.Contains(out, "bili-grid pb-topic-list") || !strings.Contains(out, "<card>") {
		t.Fatalf("grid/card missing: %s", out)
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func testTopicListEmpty(t *testing.T) {
	out := renderTopicListBlock(t, map[string]any{"component": "topic_list"}, TopicListRuntime{})
	if strings.Contains(out, "bili-grid") {
		t.Fatal("grid must be omitted for empty list")
	}
}

func testTopicListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "topic/index",
		"regions": {
			"content": [{"component": "topic_list", "props": {"num": 8, "by": "hits", "order": "desc", "card": "poster-h"}}]
		}
	}`)
	out := s.SanitizePbPage("topic/index", page)
	b := blockByComponent(asPage(out), "content", "topic_list")
	if b == nil {
		t.Fatal("topic_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 8 || props["by"] != "hits" || props["card"] != "poster-h" {
		t.Fatalf("sanitized props = %v, want num 8 by hits card poster-h", props)
	}
}
