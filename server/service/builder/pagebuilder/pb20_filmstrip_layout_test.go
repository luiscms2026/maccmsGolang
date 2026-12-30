package pagebuilder

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	filmstiplayout "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-filmstrip_layout-template-twig"
)

// TestPB20 is the PB20 entry: it locks the filmstrip_layout component wiring —
// the page-tree -> typed-props -> HTML chain through the filmstiplayout
// component — under stable sub-test names so `go test -run '^TestPB20$'`
// selects every case instead of matching zero tests.
func TestPB20(t *testing.T) {
	t.Run("seed_renders_surround_layout", testFilmstripSeed)
	t.Run("props_type_and_fallback", testFilmstripType)
	t.Run("child_type_inheritance", testFilmstripInherit)
	t.Run("feed_dispatch_content_feed", testFilmstripFeed)
	t.Run("empty_slots_render_wrapper", testFilmstripEmpty)
	t.Run("illegal_type_rejected", testFilmstripIllegal)
	t.Run("sanitizer_preserves", testFilmstripSanitizerPreserves)
}

// filmstripChildRenderer renders a child as "kind:component(type=N)" so tests
// can observe the inherited type.
func filmstripChildRenderer(t *testing.T) filmstiplayout.ChildRenderer {
	return func(w io.Writer, kind filmstiplayout.ChildKind, c filmstiplayout.Child) error {
		t.Helper()
		tp, _ := c.Props["type"]
		_, err := fmt.Fprintf(w, "%s:%s(type=%v)", kind, c.Component, tp)
		return err
	}
}

func renderFilmstripBlock(t *testing.T, block map[string]any, rt FilmstripLayoutRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderFilmstripLayout(&buf, block, rt); err != nil {
		t.Fatalf("RenderFilmstripLayout: %v", err)
	}
	return buf.String()
}

func testFilmstripSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindFilmstripLayoutBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no filmstrip_layout block")
	}
	out := renderFilmstripBlock(t, block, FilmstripLayoutRuntime{TopTypeID: 1, Child: filmstripChildRenderer(t)})
	if !strings.Contains(out, `class="bili-feed pb-cf"`) || !strings.Contains(out, `data-pb-surround-layout`) {
		t.Fatalf("seed render missing wrapper: %s", out)
	}
	// banner (vod_carousel) + feed (vod_list) children render.
	if !strings.Contains(out, "vod_carousel") || !strings.Contains(out, "vod_list") {
		t.Fatalf("seed render missing children: %s", out)
	}
}

func testFilmstripType(t *testing.T) {
	// explicit props.type wins over the fallback.
	block := map[string]any{"component": "filmstrip_layout", "props": map[string]any{"type": 9}}
	out := renderFilmstripBlock(t, block, FilmstripLayoutRuntime{TopTypeID: 1, Child: filmstripChildRenderer(t)})
	if !strings.Contains(out, `data-pb-surround-type="9"`) {
		t.Fatalf("explicit type missing: %s", out)
	}

	// unset type -> fallback TopTypeID.
	block = map[string]any{"component": "filmstrip_layout"}
	out = renderFilmstripBlock(t, block, FilmstripLayoutRuntime{TopTypeID: 3, Child: filmstripChildRenderer(t)})
	if !strings.Contains(out, `data-pb-surround-type="3"`) {
		t.Fatalf("fallback type missing: %s", out)
	}

	// no fallback -> no data-pb-surround-type.
	block = map[string]any{"component": "filmstrip_layout"}
	out = renderFilmstripBlock(t, block, FilmstripLayoutRuntime{Child: filmstripChildRenderer(t)})
	if strings.Contains(out, `data-pb-surround-type=`) {
		t.Fatalf("no fallback must omit data-pb-surround-type: %s", out)
	}
}

func testFilmstripInherit(t *testing.T) {
	block := map[string]any{
		"component": "filmstrip_layout",
		"props":     map[string]any{"type": 7},
		"slots": map[string]any{
			"banner": []any{map[string]any{"component": "vod_carousel", "props": map[string]any{"type": 0}}},
			"feed":   []any{map[string]any{"component": "vod_list", "props": map[string]any{"type": 5}}},
		},
	}
	out := renderFilmstripBlock(t, block, FilmstripLayoutRuntime{Child: filmstripChildRenderer(t)})
	// banner child type 0 inherits layout type 7; feed child type 5 stays.
	if !strings.Contains(out, "vod_carousel(type=7)") {
		t.Fatalf("banner child must inherit type 7: %s", out)
	}
	if !strings.Contains(out, "vod_list(type=5)") {
		t.Fatalf("feed child must keep its explicit type 5: %s", out)
	}
}

func testFilmstripFeed(t *testing.T) {
	block := map[string]any{
		"component": "filmstrip_layout",
		"slots": map[string]any{
			"feed": []any{map[string]any{"component": "content_feed", "props": map[string]any{}}},
		},
	}
	out := renderFilmstripBlock(t, block, FilmstripLayoutRuntime{Child: filmstripChildRenderer(t)})
	// feed child with component=content_feed dispatches to KindFeed.
	if !strings.Contains(out, "feed:content_feed") {
		t.Fatalf("content_feed dispatch missing: %s", out)
	}
}

func testFilmstripEmpty(t *testing.T) {
	out := renderFilmstripBlock(t, map[string]any{"component": "filmstrip_layout"}, FilmstripLayoutRuntime{})
	if !strings.Contains(out, `data-pb-surround-layout`) {
		t.Fatal("empty slots must still render the wrapper")
	}
	if strings.Contains(out, "vod_carousel") {
		t.Fatal("empty slots must not render children")
	}
}

func testFilmstripIllegal(t *testing.T) {
	block := map[string]any{"component": "filmstrip_layout", "props": map[string]any{"type": -1}}
	var buf bytes.Buffer
	if err := RenderFilmstripLayout(&buf, block, FilmstripLayoutRuntime{}); err == nil {
		t.Fatal("negative type must error")
	}
	if buf.Len() != 0 {
		t.Fatalf("negative type wrote output before error: %q", buf.String())
	}
}

func testFilmstripSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "index/index",
		"regions": {
			"content": [{"component": "filmstrip_layout", "props": {"type": 0}, "slots": {"banner": [{"component": "vod_carousel"}]}}]
		}
	}`)
	out := s.SanitizeHomepageStep(map[string]any{"page": page}, nil)
	b := blockByComponent(asPage(out["page"]), "content", "filmstrip_layout")
	if b == nil {
		t.Fatal("filmstrip_layout block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["type"] != 0 {
		t.Fatalf("sanitized type = %v, want 0", props["type"])
	}
}
