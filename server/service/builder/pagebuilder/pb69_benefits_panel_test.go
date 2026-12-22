package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	benefitspanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-benefits_panel-template-twig"
)

// TestPB69 is the PB69 entry: it locks the benefits_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the benefitspanel component
// — under stable sub-test names so `go test -run '^TestPB69$'` selects every
// case instead of matching zero tests.
func TestPB69(t *testing.T) {
	t.Run("props_variant", testBenefitsPanelProps)
	t.Run("render_member", testBenefitsPanelRender)
	t.Run("render_guest", testBenefitsPanelGuest)
	t.Run("sanitizer_preserves", testBenefitsPanelSanitizerPreserves)
}

func renderBenefitsPanelBlock(t *testing.T, block map[string]any, rt BenefitsPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderBenefitsPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderBenefitsPanel: %v", err)
	}
	return buf.String()
}

func testBenefitsPanelProps(t *testing.T) {
	block := map[string]any{"component": "benefits_panel", "props": map[string]any{"variant": "minimal"}}
	if p := BenefitsPanelProps(block); p.Variant != "minimal" {
		t.Fatalf("variant = %q, want minimal", p.Variant)
	}
	if p := BenefitsPanelProps(map[string]any{"component": "benefits_panel"}); p.Variant != "default" {
		t.Fatalf("default variant = %q, want default", p.Variant)
	}
}

func testBenefitsPanelRender(t *testing.T) {
	rt := BenefitsPanelRuntime{
		User: benefitspanel.User{
			UserID:     7,
			UserPoints: 1234,
			Group:      &benefitspanel.Group{GroupName: "黄金会员", GroupID: "3"},
		},
		Routes: benefitspanel.Routes{Upgrade: "/user/upgrade", Login: "/user/login"},
		Now:    0,
	}
	block := map[string]any{"component": "benefits_panel", "props": map[string]any{"variant": "default"}}
	out := renderBenefitsPanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="benefits_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "黄金会员") {
		t.Fatalf("group name missing: %s", out)
	}
	if !strings.Contains(out, "1234") {
		t.Fatalf("points missing: %s", out)
	}
	if !strings.Contains(out, `href="/user/upgrade"`) || !strings.Contains(out, "马上升级") {
		t.Fatalf("upgrade cta missing: %s", out)
	}
}

func testBenefitsPanelGuest(t *testing.T) {
	rt := BenefitsPanelRuntime{
		Routes: benefitspanel.Routes{Upgrade: "/user/upgrade", Login: "/user/login"},
	}
	out := renderBenefitsPanelBlock(t, map[string]any{"component": "benefits_panel"}, rt)
	if !strings.Contains(out, "pb-benefits--guest") {
		t.Fatalf("guest branch missing: %s", out)
	}
	if !strings.Contains(out, `href="/user/login"`) || !strings.Contains(out, "登录") {
		t.Fatalf("login link missing: %s", out)
	}
}

func testBenefitsPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/benefits",
		"regions": {
			"content": [{"component": "benefits_panel", "props": {"variant": "default"}}]
		}
	}`)
	out := s.SanitizePbPage("user/benefits", page)
	b := blockByComponent(asPage(out), "content", "benefits_panel")
	if b == nil {
		t.Fatal("benefits_panel block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["variant"] != "default" {
		t.Fatalf("sanitized props = %v, want variant default", props)
	}
}
