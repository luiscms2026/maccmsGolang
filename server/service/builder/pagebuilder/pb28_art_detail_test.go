package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	artdetailtemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-art_detail-template-twig"
)

// TestPB28 is the PB28 entry: it locks the art_detail component wiring — the
// page-tree -> typed-props -> HTML chain through the artdetailtemplate
// component — under stable sub-test names so `go test -run '^TestPB28$'`
// selects every case instead of matching zero tests.
func TestPB28(t *testing.T) {
	t.Run("props_defaults", testArtDetailDefaults)
	t.Run("art_zero_renders_nothing", testArtDetailZero)
	t.Run("render_hero", testArtDetailHero)
	t.Run("props_explicit_false", testArtDetailToggle)
	t.Run("illegal_card_rejected", testArtDetailIllegal)
	t.Run("escaping_name", testArtDetailEscaping)
	t.Run("sanitizer_preserves", testArtDetailSanitizerPreserves)
}

func renderArtDetailBlock(t *testing.T, block map[string]any, rt ArtDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderArtDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderArtDetail: %v", err)
	}
	return buf.String()
}

func artDetailArt() artdetailtemplate.Art {
	return artdetailtemplate.Art{
		ArtID:    5,
		ArtName:  "示例小说",
		ArtPic:   "cover.jpg",
		ArtBlurb: "简介",
		ArtHits:  100,
		TypeName: "玄幻",
		TypeURL:  "/art/type/1",
		PageList: []artdetailtemplate.Page{{Page: 1, Title: "第一章"}, {Page: 2}},
	}
}

func testArtDetailDefaults(t *testing.T) {
	rt := ArtDetailRuntime{Art: artDetailArt()}
	out := renderArtDetailBlock(t, map[string]any{"component": "art_detail"}, rt)
	if !strings.Contains(out, `data-component="art_detail"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testArtDetailZero(t *testing.T) {
	rt := ArtDetailRuntime{Art: artdetailtemplate.Art{ArtID: 0}}
	if out := renderArtDetailBlock(t, map[string]any{"component": "art_detail"}, rt); out != "" {
		t.Fatalf("art id 0 must render nothing, got %q", out)
	}
}

func testArtDetailHero(t *testing.T) {
	rt := ArtDetailRuntime{Art: artDetailArt()}
	out := renderArtDetailBlock(t, map[string]any{"component": "art_detail"}, rt)
	for _, want := range []string{
		"示例小说",
		"玄幻",
		`data-component="art_detail"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("hero missing %q\nfull: %s", want, out)
		}
	}
	// has cover -> cover variant class present.
	if !strings.Contains(out, `pb-art-detail--has-cover`) {
		t.Fatal("hero must render the has-cover variant")
	}
}

func testArtDetailToggle(t *testing.T) {
	rt := ArtDetailRuntime{Art: artDetailArt()}
	// show_toc=false -> no TOC section.
	block := map[string]any{"component": "art_detail", "props": map[string]any{"show_toc": false}}
	out := renderArtDetailBlock(t, block, rt)
	if strings.Contains(out, `id="media-eps"`) {
		t.Fatal("show_toc=false must hide the TOC")
	}
}

func testArtDetailIllegal(t *testing.T) {
	block := map[string]any{"component": "art_detail", "props": map[string]any{"card": "hero"}}
	var buf bytes.Buffer
	if err := RenderArtDetail(&buf, block, ArtDetailRuntime{Art: artDetailArt()}); err == nil {
		t.Fatal("unknown card must error")
	}
	if buf.Len() != 0 {
		t.Fatalf("unknown card wrote output before error: %q", buf.String())
	}
}

func testArtDetailEscaping(t *testing.T) {
	art := artDetailArt()
	art.ArtName = `<script>alert(1)</script>`
	rt := ArtDetailRuntime{Art: art}
	out := renderArtDetailBlock(t, map[string]any{"component": "art_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("art name must be HTML-escaped")
	}
}

func testArtDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "art/detail",
		"regions": {
			"content": [{"component": "art_detail", "props": {"show_toc": true, "show_intro": true, "card": "poster-v", "ratio": "default"}}]
		}
	}`)
	out := s.SanitizePbPage("art/detail", page)
	b := blockByComponent(asPage(out), "content", "art_detail")
	if b == nil {
		t.Fatal("art_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_toc"] != true || props["card"] != "poster-v" {
		t.Fatalf("sanitized props = %v, want show_toc true card poster-v", props)
	}
}
