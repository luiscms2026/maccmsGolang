package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	actorlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-actor_list-template-twig"
)

// TestPB40 is the PB40 entry: it locks the actor_list component wiring — the
// page-tree -> typed-props -> HTML chain through the actorlist component —
// under stable sub-test names so `go test -run '^TestPB40$'` selects every case
// instead of matching zero tests.
func TestPB40(t *testing.T) {
	t.Run("props_defaults", testActorListDefaults)
	t.Run("render_items", testActorListItems)
	t.Run("empty_list", testActorListEmpty)
	t.Run("paging_grid_num", testActorListPaging)
	t.Run("sanitizer_preserves", testActorListSanitizerPreserves)
}

func renderActorListBlock(t *testing.T, block map[string]any, rt ActorListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderActorList(&buf, block, rt); err != nil {
		t.Fatalf("RenderActorList: %v", err)
	}
	return buf.String()
}

func actorListCard(t *testing.T) actorlist.CardRenderer {
	return func(w io.Writer, item any) error {
		t.Helper()
		m := item.(map[string]any)
		_, err := io.WriteString(w, "actor-"+stringOf(m["id"]))
		return err
	}
}

func testActorListDefaults(t *testing.T) {
	rt := ActorListRuntime{Items: []any{map[string]any{"id": 1}}, Card: actorListCard(t)}
	out := renderActorListBlock(t, map[string]any{"component": "actor_list"}, rt)
	if !strings.Contains(out, `data-component="actor_list"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
	if !strings.Contains(out, "actor-1") {
		t.Fatalf("defaults: missing actor card: %s", out)
	}
}

func testActorListItems(t *testing.T) {
	rt := ActorListRuntime{
		Items: []any{map[string]any{"id": 1}, map[string]any{"id": 2}},
		Card:  actorListCard(t),
	}
	out := renderActorListBlock(t, map[string]any{"component": "actor_list"}, rt)
	if !strings.Contains(out, "actor-1") || !strings.Contains(out, "actor-2") {
		t.Fatalf("expected actor cards 1 and 2, got: %s", out)
	}
}

func testActorListEmpty(t *testing.T) {
	rt := ActorListRuntime{Empty: func(w io.Writer, p actorlist.EmptyProps) error {
		_, err := io.WriteString(w, "<empty title="+p.Title+"/>")
		return err
	}}
	out := renderActorListBlock(t, map[string]any{"component": "actor_list"}, rt)
	// no paging -> empty title 暂无演员.
	if !strings.Contains(out, "暂无演员") {
		t.Fatalf("empty list missing default empty title: %s", out)
	}
}

func testActorListPaging(t *testing.T) {
	rt := ActorListRuntime{
		Items:  []any{map[string]any{"id": 1}},
		Card:   actorListCard(t),
		Paging: func(w io.Writer) error { _, err := io.WriteString(w, "<paging/>"); return err },
	}
	block := map[string]any{"component": "actor_list", "props": map[string]any{"paging": true}}
	out := renderActorListBlock(t, block, rt)
	if !strings.Contains(out, "<paging/>") {
		t.Fatalf("paging footer missing: %s", out)
	}
}

func testActorListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "actor/index",
		"regions": {
			"content": [{"component": "actor_list", "props": {"type": 0, "num": 12, "by": "hits_week", "order": "desc"}}]
		}
	}`)
	out := s.SanitizePbPage("actor/index", page)
	b := blockByComponent(asPage(out), "content", "actor_list")
	if b == nil {
		t.Fatal("actor_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 12 || props["by"] != "hits_week" {
		t.Fatalf("sanitized props = %v, want num 12 by hits_week", props)
	}
}
