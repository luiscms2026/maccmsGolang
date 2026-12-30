package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	sitemap "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-site_map-template-twig"
)

// TestPB62 is the PB62 entry: it locks the site_map component wiring — the
// page-tree -> typed-props -> HTML chain through the sitemap component — under
// stable sub-test names so `go test -run '^TestPB62$'` selects every case
// instead of matching zero tests.
func TestPB62(t *testing.T) {
	t.Run("props_recent_num", testSiteMapProps)
	t.Run("render_map", testSiteMapRender)
	t.Run("sanitizer_preserves", testSiteMapSanitizerPreserves)
}

func renderSiteMapBlock(t *testing.T, block map[string]any, rt SiteMapRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderSiteMap(&buf, block, rt); err != nil {
		t.Fatalf("RenderSiteMap: %v", err)
	}
	return buf.String()
}

func testSiteMapProps(t *testing.T) {
	block := map[string]any{"component": "site_map", "props": map[string]any{"recent_num": 30}}
	if p := SiteMapProps(block); p.RecentNum != 30 {
		t.Fatalf("recent_num = %d, want 30", p.RecentNum)
	}
	if p := SiteMapProps(map[string]any{"component": "site_map"}); p.RecentNum != 24 {
		t.Fatalf("default recent_num = %d, want 24", p.RecentNum)
	}
}

func testSiteMapRender(t *testing.T) {
	rt := SiteMapRuntime{
		VodTypes:    func() []sitemap.TypeItem { return []sitemap.TypeItem{{TypeID: 1, TypeName: "电影"}} },
		TypeURL:     func(t sitemap.TypeItem) string { return "/type/1" },
		NavURL:      func(route string) string { return "/" + route },
		RecentItems: func() []sitemap.RecentItem { return []sitemap.RecentItem{{VodID: 1, VodName: "最近1"}} },
	}
	block := map[string]any{"component": "site_map", "props": map[string]any{"recent_num": 24}}
	out := renderSiteMapBlock(t, block, rt)
	if !strings.Contains(out, `data-component="site_map"`) || !strings.Contains(out, "影视栏目") || !strings.Contains(out, "电影") {
		t.Fatalf("map missing: %s", out)
	}
	if !strings.Contains(out, "最近更新") || !strings.Contains(out, "最近1") {
		t.Fatalf("recent missing: %s", out)
	}
	if !strings.Contains(out, "站点导航") {
		t.Fatalf("nav panel missing: %s", out)
	}
}

func testSiteMapSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "map/index",
		"regions": {
			"content": [{"component": "site_map", "props": {"recent_num": 24}}]
		}
	}`)
	out := s.SanitizePbPage("map/index", page)
	b := blockByComponent(asPage(out), "content", "site_map")
	if b == nil {
		t.Fatal("site_map block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["recent_num"]) != 24 {
		t.Fatalf("sanitized props = %v, want recent_num 24", props)
	}
}
