package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	websitelist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-website_list-template-twig"
)

// TestPB66 is the PB66 entry: it locks the website_list component wiring — the
// page-tree -> typed-props -> HTML chain through the websitelist component —
// under stable sub-test names so `go test -run '^TestPB66$'` selects every case
// instead of matching zero tests.
func TestPB66(t *testing.T) {
	t.Run("props_defaults", testWebsiteListProps)
	t.Run("render_rows", testWebsiteListRender)
	t.Run("empty_no_rows", testWebsiteListEmpty)
	t.Run("sanitizer_preserves", testWebsiteListSanitizerPreserves)
}

func renderWebsiteListBlock(t *testing.T, block map[string]any, rt WebsiteListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderWebsiteList(&buf, block, rt); err != nil {
		t.Fatalf("RenderWebsiteList: %v", err)
	}
	return buf.String()
}

func testWebsiteListProps(t *testing.T) {
	block := map[string]any{"component": "website_list", "props": map[string]any{"num": 16, "by": "time", "card": "poster-v"}}
	p := WebsiteListProps(block)
	if p.Num != 16 || p.By != "time" || p.Card != "poster-v" {
		t.Fatalf("props = %+v, want num 16 by time card poster-v", p)
	}
	// absent props -> defaults (num 8, by hits, card poster-h).
	if p := WebsiteListProps(map[string]any{"component": "website_list"}); p.Num != 8 || p.By != "hits" || p.Card != "poster-h" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testWebsiteListRender(t *testing.T) {
	rt := WebsiteListRuntime{
		Items:        []websitelist.Item{1},
		CoverClasses: func(p websitelist.Props) string { return "pb-cover" },
		Card: func(w io.Writer, it websitelist.Item) error {
			_, err := w.Write([]byte("<row>"))
			return err
		},
		Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
			_, err := w.Write([]byte("<footer>"))
			return err
		},
	}
	block := map[string]any{"component": "website_list", "props": map[string]any{"num": 8}}
	out := renderWebsiteListBlock(t, block, rt)
	if !strings.Contains(out, "rows pb-website-list") || !strings.Contains(out, "<row>") {
		t.Fatalf("rows/card missing: %s", out)
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func testWebsiteListEmpty(t *testing.T) {
	out := renderWebsiteListBlock(t, map[string]any{"component": "website_list"}, WebsiteListRuntime{})
	if strings.Contains(out, "rows pb-website-list") {
		t.Fatal("rows wrapper must be omitted for empty list")
	}
}

func testWebsiteListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "website/show",
		"regions": {
			"content": [{"component": "website_list", "props": {"num": 8, "by": "hits", "order": "desc", "card": "poster-h"}}]
		}
	}`)
	out := s.SanitizePbPage("website/show", page)
	b := blockByComponent(asPage(out), "content", "website_list")
	if b == nil {
		t.Fatal("website_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 8 || props["by"] != "hits" || props["card"] != "poster-h" {
		t.Fatalf("sanitized props = %v, want num 8 by hits card poster-h", props)
	}
}
