package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	breadcrumb "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-breadcrumb-template-twig"
)

// TestPB42 is the PB42 entry: it locks the breadcrumb component wiring — the
// page-tree -> typed-props -> HTML chain through the breadcrumb component —
// under stable sub-test names so `go test -run '^TestPB42$'` selects every case
// instead of matching zero tests.
func TestPB42(t *testing.T) {
	t.Run("auto_derivation", testBreadcrumbAuto)
	t.Run("explicit_items", testBreadcrumbExplicit)
	t.Run("escaping", testBreadcrumbEscaping)
	t.Run("sanitizer_preserves", testBreadcrumbSanitizerPreserves)
}

func renderBreadcrumbBlock(t *testing.T, block map[string]any, rt BreadcrumbRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderBreadcrumb(&buf, block, rt); err != nil {
		t.Fatalf("RenderBreadcrumb: %v", err)
	}
	return buf.String()
}

func testBreadcrumbAuto(t *testing.T) {
	rt := BreadcrumbRuntime{Context: breadcrumb.Context{HomePath: "/", TypeName: "电影"}}
	out := renderBreadcrumbBlock(t, map[string]any{"component": "breadcrumb"}, rt)
	if !strings.Contains(out, "首页") || !strings.Contains(out, "电影") {
		t.Fatalf("auto items missing: %s", out)
	}
	if !strings.Contains(out, "pb-breadcrumb mac-crumb") {
		t.Fatalf("wrapper missing: %s", out)
	}
}

func testBreadcrumbExplicit(t *testing.T) {
	block := map[string]any{
		"component": "breadcrumb",
		"props": map[string]any{
			"auto": false,
			"sep":  "/",
			"items": []any{
				map[string]any{"name": "首页", "url": "/", "lang": "string_home"},
				map[string]any{"name": "电影"},
			},
		},
	}
	out := renderBreadcrumbBlock(t, block, BreadcrumbRuntime{})
	if !strings.Contains(out, `href="/"`) || !strings.Contains(out, "电影") {
		t.Fatalf("explicit items missing: %s", out)
	}
	if !strings.Contains(out, `pb-breadcrumb__sep">/</span>`) {
		t.Fatalf("custom sep missing: %s", out)
	}
}

func testBreadcrumbEscaping(t *testing.T) {
	block := map[string]any{
		"component": "breadcrumb",
		"props": map[string]any{
			"auto": false,
			"items": []any{
				map[string]any{"name": `<script>alert(1)</script>`, "url": "javascript:alert(1)"},
			},
		},
	}
	out := renderBreadcrumbBlock(t, block, BreadcrumbRuntime{})
	if strings.Contains(out, `<script>`) {
		t.Fatal("name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("javascript: href must be neutralized")
	}
}

func testBreadcrumbSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/play",
		"regions": {
			"content": [{"component": "breadcrumb", "props": {"auto": true, "sep": "›"}}]
		}
	}`)
	out := s.SanitizePbPage("vod/play", page)
	b := blockByComponent(asPage(out), "content", "breadcrumb")
	if b == nil {
		t.Fatal("breadcrumb block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["auto"] != true || props["sep"] != "›" {
		t.Fatalf("sanitized props = %v, want auto true sep ›", props)
	}
}
