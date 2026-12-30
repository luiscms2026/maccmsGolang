package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	actordetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-actor_detail-template-twig"
)

// TestPB27 is the PB27 entry: it locks the actor_detail component wiring — the
// page-tree -> typed-props -> HTML chain through the actordetail component —
// under stable sub-test names so `go test -run '^TestPB27$'` selects every case
// instead of matching zero tests.
func TestPB27(t *testing.T) {
	t.Run("props_defaults", testActorDetailDefaults)
	t.Run("actor_zero_renders_nothing", testActorDetailZero)
	t.Run("render_actor_header", testActorDetailHeader)
	t.Run("intro_panel_toggle", testActorDetailIntro)
	t.Run("vod_cards_render", testActorDetailCards)
	t.Run("illegal_num_rejected", testActorDetailIllegal)
	t.Run("escaping_name", testActorDetailEscaping)
	t.Run("sanitizer_preserves", testActorDetailSanitizerPreserves)
}

func renderActorDetailBlock(t *testing.T, block map[string]any, rt ActorDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderActorDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderActorDetail: %v", err)
	}
	return buf.String()
}

func actorDetailActor() actordetail.Actor {
	return actordetail.Actor{
		ID:       7,
		Pic:      "avatar.jpg",
		Name:     "张三",
		Area:     "中国",
		Sex:      "男",
		Birthday: "1990-01-01",
		Content:  "<p>介绍内容</p>",
	}
}

func testActorDetailDefaults(t *testing.T) {
	rt := ActorDetailRuntime{Actor: actorDetailActor(), Items: []any{map[string]any{"vod_id": 1}}}
	out := renderActorDetailBlock(t, map[string]any{"component": "actor_detail"}, rt)
	// default vod panel title 相关推荐 (vod_title empty -> default).
	if !strings.Contains(out, "相关推荐") {
		t.Fatal("default vod_title 相关推荐 missing")
	}
}

func testActorDetailZero(t *testing.T) {
	rt := ActorDetailRuntime{Actor: actordetail.Actor{ID: 0}}
	if out := renderActorDetailBlock(t, map[string]any{"component": "actor_detail"}, rt); out != "" {
		t.Fatalf("actor id 0 must render nothing, got %q", out)
	}
}

func testActorDetailHeader(t *testing.T) {
	rt := ActorDetailRuntime{Actor: actorDetailActor()}
	out := renderActorDetailBlock(t, map[string]any{"component": "actor_detail"}, rt)
	for _, want := range []string{
		`data-component="actor_detail"`,
		"张三",
		"中国",
		"男",
		"1990-01-01",
		`href="/actor"`, // 明星 breadcrumb
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("header missing %q\nfull: %s", want, out)
		}
	}
}

func testActorDetailIntro(t *testing.T) {
	// show_intro true (default) + content -> intro panel.
	rt := ActorDetailRuntime{Actor: actorDetailActor()}
	out := renderActorDetailBlock(t, map[string]any{"component": "actor_detail"}, rt)
	if !strings.Contains(out, `<p>介绍内容</p>`) {
		t.Fatal("intro content must be emitted verbatim")
	}
	// show_intro false -> no intro.
	block := map[string]any{"component": "actor_detail", "props": map[string]any{"show_intro": false}}
	out = renderActorDetailBlock(t, block, rt)
	if strings.Contains(out, "介绍内容") {
		t.Fatal("show_intro=false must hide the intro")
	}
}

func testActorDetailCards(t *testing.T) {
	rt := ActorDetailRuntime{
		Actor: actorDetailActor(),
		Items: []any{map[string]any{"vod_id": 1}, map[string]any{"vod_id": 2}},
		Card: func(w io.Writer, item any) error {
			m := item.(map[string]any)
			_, err := io.WriteString(w, "card-"+stringOf(m["vod_id"]))
			return err
		},
	}
	out := renderActorDetailBlock(t, map[string]any{"component": "actor_detail"}, rt)
	if !strings.Contains(out, "card-1") || !strings.Contains(out, "card-2") {
		t.Fatalf("vod cards missing: %s", out)
	}
}

func testActorDetailIllegal(t *testing.T) {
	for _, props := range []map[string]any{{"num": 3}, {"num": 49}} {
		block := map[string]any{"component": "actor_detail", "props": props}
		var buf bytes.Buffer
		if err := RenderActorDetail(&buf, block, ActorDetailRuntime{Actor: actorDetailActor()}); err == nil {
			t.Fatalf("RenderActorDetail(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderActorDetail(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}
}

func testActorDetailEscaping(t *testing.T) {
	actor := actorDetailActor()
	actor.Name = `<script>alert(1)</script>`
	rt := ActorDetailRuntime{Actor: actor}
	out := renderActorDetailBlock(t, map[string]any{"component": "actor_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("actor name must be HTML-escaped")
	}
}

func testActorDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "actor/detail",
		"regions": {
			"content": [{"component": "actor_detail", "props": {"show_intro": true, "num": 12, "vod_title": "", "vod_title_lang": "string_xgtj"}}]
		}
	}`)
	out := s.SanitizePbPage("actor/detail", page)
	b := blockByComponent(asPage(out), "content", "actor_detail")
	if b == nil {
		t.Fatal("actor_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["num"] != 12 || props["show_intro"] != true {
		t.Fatalf("sanitized props = %v, want num 12 show_intro true", props)
	}
}
