package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	voddetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-vod_detail-template-twig"
)

// TestPB37 is the PB37 entry: it locks the vod_detail component wiring — the
// page-tree -> typed-props -> HTML chain through the voddetail component —
// under stable sub-test names so `go test -run '^TestPB37$'` selects every case
// instead of matching zero tests.
func TestPB37(t *testing.T) {
	t.Run("props_defaults", testVodDetailDefaults)
	t.Run("vod_zero_renders_nothing", testVodDetailZero)
	t.Run("render_hero", testVodDetailHero)
	t.Run("intro_panel", testVodDetailIntro)
	t.Run("episodes_render", testVodDetailEpisodes)
	t.Run("escaping_name", testVodDetailEscaping)
	t.Run("sanitizer_preserves", testVodDetailSanitizerPreserves)
}

func renderVodDetailBlock(t *testing.T, block map[string]any, rt VodDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderVodDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderVodDetail: %v", err)
	}
	return buf.String()
}

func vodDetailContext() voddetail.Context {
	return voddetail.Context{
		VodID:      8,
		VodName:    "示例影片",
		VodPic:     "cover.jpg",
		VodBlurb:   "简介",
		VodContent: "<p>内容</p>",
		VodHits:    500,
		TypeName:   "电影",
	}
}

func testVodDetailDefaults(t *testing.T) {
	rt := VodDetailRuntime{Context: vodDetailContext()}
	out := renderVodDetailBlock(t, map[string]any{"component": "vod_detail"}, rt)
	if !strings.Contains(out, `data-component="vod_detail"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testVodDetailZero(t *testing.T) {
	rt := VodDetailRuntime{Context: voddetail.Context{VodID: 0}}
	if out := renderVodDetailBlock(t, map[string]any{"component": "vod_detail"}, rt); out != "" {
		t.Fatalf("vod id 0 must render nothing, got %q", out)
	}
}

func testVodDetailHero(t *testing.T) {
	rt := VodDetailRuntime{Context: vodDetailContext(), LangKnown: func(label, lang string) bool { return true }}
	out := renderVodDetailBlock(t, map[string]any{"component": "vod_detail"}, rt)
	for _, want := range []string{
		"示例影片",
		"电影",
		`data-component="vod_detail"`,
		`data-lang="string_stat_plays"`, // 播放 stat
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("hero missing %q\nfull: %s", want, out)
		}
	}
}

func testVodDetailIntro(t *testing.T) {
	rt := VodDetailRuntime{Context: vodDetailContext()}
	out := renderVodDetailBlock(t, map[string]any{"component": "vod_detail"}, rt)
	if !strings.Contains(out, `<p>内容</p>`) {
		t.Fatal("intro content must be emitted verbatim")
	}
	block := map[string]any{"component": "vod_detail", "props": map[string]any{"show_intro": false}}
	out = renderVodDetailBlock(t, block, rt)
	if strings.Contains(out, "内容") {
		t.Fatal("show_intro=false must hide the intro")
	}
}

func testVodDetailEpisodes(t *testing.T) {
	rt := VodDetailRuntime{
		Context: vodDetailContext(),
		PlayList: []voddetail.EpisodeGroup{
			{SID: 1, FromName: "来源A", URLs: []voddetail.Episode{{NID: 1, Name: "第1集"}, {NID: 2, Name: "第2集"}}},
		},
		PlayURLFor: func(sid, nid int) string { return "/play/" + string(rune('0'+sid)) + "/" + string(rune('0'+nid)) },
	}
	out := renderVodDetailBlock(t, map[string]any{"component": "vod_detail"}, rt)
	if !strings.Contains(out, `id="media-eps"`) {
		t.Fatalf("episodes section missing: %s", out)
	}
	if !strings.Contains(out, "第1集") || !strings.Contains(out, "第2集") {
		t.Fatal("episode names missing")
	}
}

func testVodDetailEscaping(t *testing.T) {
	ctx := vodDetailContext()
	ctx.VodName = `<script>alert(1)</script>`
	rt := VodDetailRuntime{Context: ctx}
	out := renderVodDetailBlock(t, map[string]any{"component": "vod_detail"}, rt)
	// the component itself inlines a cover-shape <script>, so assert on the
	// injected payload specifically.
	if strings.Contains(out, `<script>alert(1)`) {
		t.Fatal("vod name must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatal("vod name must render as escaped text")
	}
}

func testVodDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "vod_detail", "props": {"show_intro": true, "card": "poster-h", "ratio": "default"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "vod_detail")
	if b == nil {
		t.Fatal("vod_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_intro"] != true || props["card"] != "poster-h" {
		t.Fatalf("sanitized props = %v, want show_intro true card poster-h", props)
	}
}
