package spacer

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p Props) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "spacer" {
		t.Fatalf("ID = %q, want spacer", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_spacer" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "layout" || m.Kind != "spacer" {
		t.Fatalf("Category/Kind = %q/%q, want layout/spacer", m.Category, m.Kind)
	}
	if m.StyleMode != "component" {
		t.Fatalf("StyleMode = %q, want component", m.StyleMode)
	}
	if !reflect.DeepEqual(m.PeerStyles, []string{}) {
		t.Fatalf("PeerStyles = %v, want []", m.PeerStyles)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("Assets = %v", m.Assets)
	}
	if !reflect.DeepEqual(m.Context.PageTypes, []string{"home", "list", "detail"}) {
		t.Fatalf("PageTypes = %v, want [home list detail]", m.Context.PageTypes)
	}
	if !reflect.DeepEqual(m.Context.Requires, []string{}) {
		t.Fatalf("Requires = %v, want []", m.Context.Requires)
	}
}

func TestSchemaProps(t *testing.T) {
	s := Schema()
	if len(s) != 1 {
		t.Fatalf("schema prop count = %d, want 1", len(s))
	}
	p, ok := s["size"]
	if !ok || p.Type != "enum" || p.Default != "md" || p.Trait != "spacer_size" {
		t.Fatalf("size schema = %+v, want enum default md trait spacer_size", p)
	}
	if !reflect.DeepEqual(p.Values, []string{"sm", "md", "lg"}) {
		t.Fatalf("size values = %v, want [sm md lg]", p.Values)
	}
}

func TestPropsJSONContract(t *testing.T) {
	b, err := json.Marshal(DefaultProps())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{"size":"md"}` {
		t.Errorf("default props marshal mismatch: %s", b)
	}
	// unset size is omitted (the runtime default chain applies md).
	if b2, _ := json.Marshal(Props{}); string(b2) != `{}` {
		t.Errorf("empty props marshal mismatch: %s", b2)
	}
}

// ---- render ----------------------------------------------------------------

func TestRenderDefaultMedium(t *testing.T) {
	out := render(t, DefaultProps())
	want := `<div class="pb-spacer" style="height: 24px;"></div>` + "\n"
	if out != want {
		t.Fatalf("default render mismatch:\n got: %q\nwant: %q", out, want)
	}
}

func TestRenderSmall(t *testing.T) {
	out := render(t, Props{Size: "sm"})
	if !strings.Contains(out, `style="height: 12px;"`) {
		t.Fatalf("sm render missing 12px height: %s", out)
	}
	if !strings.Contains(out, `class="pb-spacer"`) {
		t.Fatalf("sm render missing spacer class: %s", out)
	}
}

func TestRenderLarge(t *testing.T) {
	out := render(t, Props{Size: "lg"})
	if !strings.Contains(out, `style="height: 48px;"`) {
		t.Fatalf("lg render missing 48px height: %s", out)
	}
}

func TestRenderMedium(t *testing.T) {
	out := render(t, Props{Size: "md"})
	if !strings.Contains(out, `style="height: 24px;"`) {
		t.Fatalf("md render missing 24px height: %s", out)
	}
}

func TestRenderEmptySizeDefaultsToMedium(t *testing.T) {
	// props.size|default('md'): empty falls back to md → 24px.
	out := render(t, Props{})
	want := `<div class="pb-spacer" style="height: 24px;"></div>` + "\n"
	if out != want {
		t.Fatalf("empty-size render mismatch:\n got: %q\nwant: %q", out, want)
	}
}

func TestRenderWhitespaceSizeTrimmed(t *testing.T) {
	out := render(t, Props{Size: "  lg  "})
	if !strings.Contains(out, `style="height: 48px;"`) {
		t.Fatalf("whitespace lg render must trim to 48px: %s", out)
	}
}

func TestRenderUnknownSizeFallsBackToMedium(t *testing.T) {
	// heights[size]|default('24px'): an unknown enum value renders at md height.
	out := render(t, Props{Size: "xl"})
	want := `<div class="pb-spacer" style="height: 24px;"></div>` + "\n"
	if out != want {
		t.Fatalf("unknown-size render mismatch:\n got: %q\nwant: %q", out, want)
	}
}

func TestRenderExactMarkupShape(t *testing.T) {
	out := render(t, Props{Size: "sm"})
	want := `<div class="pb-spacer" style="height: 12px;"></div>` + "\n"
	if out != want {
		t.Fatalf("sm exact render mismatch:\n got: %q\nwant: %q", out, want)
	}
}

func TestRenderDeterministic(t *testing.T) {
	first := render(t, Props{Size: "lg"})
	for i := 0; i < 3; i++ {
		if got := render(t, Props{Size: "lg"}); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func TestRenderNoTemplateArtifacts(t *testing.T) {
	out := render(t, Props{Size: "md"})
	for _, forbidden := range []string{"{%", "{{", "{% set", "<?", "<?php", "heights[", "props.size", "default("} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q: %s", forbidden, out)
		}
	}
}

// ---- validation ------------------------------------------------------------

func TestValidateAcceptsEnumValues(t *testing.T) {
	for _, size := range []string{"sm", "md", "lg"} {
		if err := (Props{Size: size}).Validate(); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", size, err)
		}
	}
}

func TestValidateRejectsUnknownAndEmpty(t *testing.T) {
	for _, size := range []string{"", "xl", "12px", "MD", "sm "} {
		if err := (Props{Size: size}).Validate(); err == nil {
			t.Errorf("Validate(%q) = nil, want error", size)
		}
	}
}

// ---- helpers ---------------------------------------------------------------

func TestHeightPx(t *testing.T) {
	cases := []struct {
		size, want string
	}{
		{"sm", "12px"},
		{"md", "24px"},
		{"lg", "48px"},
		{"", "24px"},
		{"xl", "24px"},
		{"SM", "24px"},
	}
	for _, c := range cases {
		if got := HeightPx(c.size); got != c.want {
			t.Errorf("HeightPx(%q) = %q, want %q", c.size, got, c.want)
		}
	}
}

func TestNormalizeProps(t *testing.T) {
	if got := NormalizeProps(Props{}); got.Size != "md" {
		t.Errorf("NormalizeProps(empty).Size = %q, want md", got.Size)
	}
	if got := NormalizeProps(Props{Size: "  lg  "}); got.Size != "lg" {
		t.Errorf("NormalizeProps(whitespace).Size = %q, want lg", got.Size)
	}
	if got := NormalizeProps(Props{Size: "xl"}); got.Size != "xl" {
		t.Errorf("NormalizeProps(unknown).Size = %q, want xl (render falls back to md height)", got.Size)
	}
	// input is not mutated.
	in := Props{Size: "  "}
	_ = NormalizeProps(in)
	if in.Size != "  " {
		t.Errorf("NormalizeProps must not mutate input: got %q", in.Size)
	}
}
