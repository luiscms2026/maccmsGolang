package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	voddown "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-vod_down-template-twig"
)

// TestPB38 is the PB38 entry: it locks the vod_down component wiring — the
// page-tree -> typed-props -> HTML chain through the voddown component — under
// stable sub-test names so `go test -run '^TestPB38$'` selects every case
// instead of matching zero tests.
func TestPB38(t *testing.T) {
	t.Run("props_defaults", testVodDownDefaults)
	t.Run("popedom_gate", testVodDownGate)
	t.Run("down_sources_render", testVodDownSources)
	t.Run("empty_down_list", testVodDownEmpty)
	t.Run("intro_panel", testVodDownIntro)
	t.Run("escaping_name", testVodDownEscaping)
	t.Run("sanitizer_preserves", testVodDownSanitizerPreserves)
}

func renderVodDownBlock(t *testing.T, block map[string]any, rt VodDownRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderVodDown(&buf, block, rt); err != nil {
		t.Fatalf("RenderVodDown: %v", err)
	}
	return buf.String()
}

func testVodDownDefaults(t *testing.T) {
	rt := VodDownRuntime{Vod: voddown.Vod{DownList: []voddown.DownSource{{From: "来源", URLs: []voddown.DownURL{{Name: "资源1", URL: "https://x/1"}}}}}}
	out := renderVodDownBlock(t, map[string]any{"component": "vod_down"}, rt)
	if !strings.Contains(out, `data-component="vod_down"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testVodDownGate(t *testing.T) {
	rt := VodDownRuntime{
		Popedom: voddown.Popedom{Code: 2, Msg: "无权限"},
		Vod:     voddown.Vod{DownList: []voddown.DownSource{{From: "x"}}},
	}
	out := renderVodDownBlock(t, map[string]any{"component": "vod_down"}, rt)
	if !strings.Contains(out, `data-popedom-code="2"`) {
		t.Fatalf("gate missing: %s", out)
	}
	if !strings.Contains(out, "无权限") {
		t.Fatal("gate message missing")
	}
}

func testVodDownSources(t *testing.T) {
	rt := VodDownRuntime{
		Vod: voddown.Vod{DownList: []voddown.DownSource{{From: "来源A", URLs: []voddown.DownURL{{Name: "资源1", URL: "https://x/1"}, {Name: "资源2", URL: "https://x/2"}}}}},
	}
	out := renderVodDownBlock(t, map[string]any{"component": "vod_down"}, rt)
	for _, want := range []string{"来源A", "资源1", "资源2", `href="https://x/1"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("sources missing %q\nfull: %s", want, out)
		}
	}
}

func testVodDownEmpty(t *testing.T) {
	rt := VodDownRuntime{Vod: voddown.Vod{}}
	out := renderVodDownBlock(t, map[string]any{"component": "vod_down"}, rt)
	// empty down list -> empty_state (暂无下载资源).
	if !strings.Contains(out, "暂无下载资源") {
		t.Fatalf("empty down list must render the empty state: %s", out)
	}
}

func testVodDownIntro(t *testing.T) {
	rt := VodDownRuntime{Vod: voddown.Vod{Pic: "cover.jpg", Name: "片", Content: "<p>介绍内容</p>"}}
	out := renderVodDownBlock(t, map[string]any{"component": "vod_down"}, rt)
	if !strings.Contains(out, "介绍内容") {
		t.Fatal("intro content missing")
	}
	// show_intro=false hides the intro.
	block := map[string]any{"component": "vod_down", "props": map[string]any{"show_intro": false}}
	out = renderVodDownBlock(t, block, rt)
	if strings.Contains(out, "介绍内容") {
		t.Fatal("show_intro=false must hide the intro")
	}
}

func testVodDownEscaping(t *testing.T) {
	rt := VodDownRuntime{Vod: voddown.Vod{DownList: []voddown.DownSource{{From: `<script>alert(1)</script>`, URLs: []voddown.DownURL{{Name: "x", URL: "https://x/1"}}}}}}
	out := renderVodDownBlock(t, map[string]any{"component": "vod_down"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("source label must be HTML-escaped")
	}
}

func testVodDownSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "vod_down", "props": {"show_intro": true}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "vod_down")
	if b == nil {
		t.Fatal("vod_down block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_intro"] != true {
		t.Fatalf("sanitized show_intro = %v, want true", props["show_intro"])
	}
}
