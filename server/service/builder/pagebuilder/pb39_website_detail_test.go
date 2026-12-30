package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	websitedetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-website_detail-template-twig"
)

// TestPB39 is the PB39 entry: it locks the website_detail component wiring —
// the page-tree -> typed-props -> HTML chain through the websitedetail
// component — under stable sub-test names so `go test -run '^TestPB39$'`
// selects every case instead of matching zero tests.
func TestPB39(t *testing.T) {
	t.Run("props_defaults", testWebsiteDetailDefaults)
	t.Run("website_zero_renders_nothing", testWebsiteDetailZero)
	t.Run("render_website_header", testWebsiteDetailHeader)
	t.Run("intro_panel_toggle", testWebsiteDetailIntro)
	t.Run("escaping_name", testWebsiteDetailEscaping)
	t.Run("sanitizer_preserves", testWebsiteDetailSanitizerPreserves)
}

func renderWebsiteDetailBlock(t *testing.T, block map[string]any, rt WebsiteDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderWebsiteDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderWebsiteDetail: %v", err)
	}
	return buf.String()
}

func websiteDetailWebsite() websitedetail.Website {
	return websitedetail.Website{
		ID:      2,
		Name:    "站点甲",
		Logo:    "logo.jpg",
		Area:    "中国",
		Lang:    "中文",
		Remarks: "备注",
		Content: "<p>介绍</p>",
		Type:    &websitedetail.WebsiteType{TypeName: "电影"},
	}
}

func testWebsiteDetailDefaults(t *testing.T) {
	rt := WebsiteDetailRuntime{Website: websiteDetailWebsite()}
	out := renderWebsiteDetailBlock(t, map[string]any{"component": "website_detail"}, rt)
	if !strings.Contains(out, `data-component="website_detail"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testWebsiteDetailZero(t *testing.T) {
	rt := WebsiteDetailRuntime{Website: websitedetail.Website{ID: 0}}
	if out := renderWebsiteDetailBlock(t, map[string]any{"component": "website_detail"}, rt); out != "" {
		t.Fatalf("website id 0 must render nothing, got %q", out)
	}
}

func testWebsiteDetailHeader(t *testing.T) {
	rt := WebsiteDetailRuntime{Website: websiteDetailWebsite()}
	out := renderWebsiteDetailBlock(t, map[string]any{"component": "website_detail"}, rt)
	for _, want := range []string{
		"站点甲",
		"中国",
		"中文",
		`href="/website"`,               // 网址 breadcrumb
		`data-lang="string_website_go"`, // 访问网站 CTA
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("header missing %q\nfull: %s", want, out)
		}
	}
}

func testWebsiteDetailIntro(t *testing.T) {
	rt := WebsiteDetailRuntime{Website: websiteDetailWebsite()}
	out := renderWebsiteDetailBlock(t, map[string]any{"component": "website_detail"}, rt)
	if !strings.Contains(out, `<p>介绍</p>`) {
		t.Fatal("intro content must be emitted verbatim")
	}
	block := map[string]any{"component": "website_detail", "props": map[string]any{"show_intro": false}}
	out = renderWebsiteDetailBlock(t, block, rt)
	if strings.Contains(out, "介绍") {
		t.Fatal("show_intro=false must hide the intro")
	}
}

func testWebsiteDetailEscaping(t *testing.T) {
	w := websiteDetailWebsite()
	w.Name = `<script>alert(1)</script>`
	rt := WebsiteDetailRuntime{Website: w}
	out := renderWebsiteDetailBlock(t, map[string]any{"component": "website_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("website name must be HTML-escaped")
	}
}

func testWebsiteDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "website/detail",
		"regions": {
			"content": [{"component": "website_detail", "props": {"show_intro": true}}]
		}
	}`)
	out := s.SanitizePbPage("website/detail", page)
	b := blockByComponent(asPage(out), "content", "website_detail")
	if b == nil {
		t.Fatal("website_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_intro"] != true {
		t.Fatalf("sanitized show_intro = %v, want true", props["show_intro"])
	}
}
