package iconuserplusinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/member_hub_menu/icons/icon-user-plus.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/>
  <circle cx="9" cy="7" r="4"/>
  <line x1="19" x2="19" y1="8" y2="14"/>
  <line x1="22" x2="16" y1="11" y2="11"/>
</svg>
`

// v11Paths is the single <path> d attribute (the "user plus" glyph: the
// person's body).
var v11Paths = []string{
	"M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2",
}

// v11Circle is the single <circle> element's attributes, in v11 order (the
// person's head).
var v11Circle = map[string]string{
	"cx": "9",
	"cy": "7",
	"r":  "4",
}

// v11Lines are the two <line> elements (the plus cross), in document order.
// Each entry is the full attribute set in v11 order.
var v11Lines = []string{
	`<line x1="19" x2="19" y1="8" y2="14"/>`,
	`<line x1="22" x2="16" y1="11" y2="11"/>`,
}

func renderString(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

// normalize lines for the parity comparison: trim trailing whitespace per line
// and drop leading/trailing empty lines, so a stray trailing newline in the
// embed does not mask a real markup difference.
func normalize(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}

// TestRenderExactMarkup asserts the rendered fragment matches the v11 inline
// body verbatim (structure, attributes and path/circle/line data, modulo
// trailing whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Inline) {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", normalize(got), normalize(v11Inline))
	}
}

// TestRenderPathMatchesV11 asserts the single <path> d attribute is
// byte-identical to v11.
func TestRenderPathMatchesV11(t *testing.T) {
	got := renderString(t)
	for i, want := range v11Paths {
		if !strings.Contains(got, `d="`+want+`"`) {
			t.Fatalf("path[%d] d=%q missing from render", i, want)
		}
	}
	if strings.Count(got, "<path ") != len(v11Paths) {
		t.Fatalf("path count = %d, want %d", strings.Count(got, "<path "), len(v11Paths))
	}
}

// TestRenderCircleMatchesV11 asserts the single <circle> element carries the
// v11 cx/cy/r attributes.
func TestRenderCircleMatchesV11(t *testing.T) {
	got := renderString(t)
	if strings.Count(got, "<circle ") != 1 {
		t.Fatalf("circle count = %d, want 1", strings.Count(got, "<circle "))
	}
	for k, want := range v11Circle {
		if !strings.Contains(got, k+`="`+want+`"`) {
			t.Fatalf("circle attr %s=%q missing from render", k, want)
		}
	}
}

// TestRenderLinesMatchV11 asserts each of the two <line> elements (the plus
// cross) is byte-identical to v11, in document order.
func TestRenderLinesMatchV11(t *testing.T) {
	got := renderString(t)
	for i, want := range v11Lines {
		if !strings.Contains(got, want) {
			t.Fatalf("line[%d] %q missing from render", i, want)
		}
	}
	if strings.Count(got, "<line ") != len(v11Lines) {
		t.Fatalf("line count = %d, want %d", strings.Count(got, "<line "), len(v11Lines))
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes and exactly one <path> + one
// <circle> + two <line> children (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount    int
		pathCount   int
		circleCount int
		lineCount   int
		svgAttrs    = map[string]string{}
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("svg is not well-formed XML: %v", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "svg":
			svgCount++
			for _, a := range start.Attr {
				svgAttrs[a.Name.Local] = a.Value
			}
		case "path":
			pathCount++
		case "circle":
			circleCount++
		case "line":
			lineCount++
		default:
			t.Fatalf("unexpected element %q in icon fragment", start.Name.Local)
		}
	}
	if svgCount != 1 {
		t.Fatalf("svg root count = %d, want 1", svgCount)
	}
	if pathCount != len(v11Paths) {
		t.Fatalf("path child count = %d, want %d", pathCount, len(v11Paths))
	}
	if circleCount != 1 {
		t.Fatalf("circle child count = %d, want 1", circleCount)
	}
	if lineCount != len(v11Lines) {
		t.Fatalf("line child count = %d, want %d", lineCount, len(v11Lines))
	}
	wantAttrs := map[string]string{
		"focusable":       "false",
		"viewBox":         "0 0 24 24",
		"fill":            "none",
		"stroke":          "currentColor",
		"stroke-width":    "2",
		"stroke-linecap":  "round",
		"stroke-linejoin": "round",
	}
	for k, want := range wantAttrs {
		if svgAttrs[k] != want {
			t.Fatalf("svg attr %s = %q, want %q", k, svgAttrs[k], want)
		}
	}
	if svgAttrs["xmlns"] != "http://www.w3.org/2000/svg" {
		t.Fatalf("svg xmlns = %q, want svg namespace", svgAttrs["xmlns"])
	}
}

// TestRenderHasNoAriaHidden is the inline-variant boundary: the .svg img/current
// variants add aria-hidden="true", but the inline fragment must not hard-code it
// (role/aria is owned by the component_icon.twig wrapper's <span>).
func TestRenderHasNoAriaHidden(t *testing.T) {
	if got := renderString(t); strings.Contains(got, "aria-hidden") {
		t.Fatalf("inline icon must not carry aria-hidden: %q", got)
	}
}

// TestRenderHasNoWrapper is the component-boundary negative: the icon is only
// the SVG fragment; the ts-icon <span>/<img> wrapper, <nav>/<ul>/<li> menu
// markup and the member_hub_menu labels belong to component_icon.twig / the
// owning component's template (different pieces), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	// NB: the glyph contains self-closing <line .../> elements, so the <li> menu
	// wrapper must be matched precisely (<li> / <li␣ / </li>), not by the bare
	// "<li" prefix which would false-match "<line".
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>", "<nav", "<ul", "<li>", "<li ", "</li>", "member-hub"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("inline icon must not emit wrapper %q: %q", forbidden, got)
		}
	}
}

// TestRenderHasNoTemplateArtifacts asserts no Twig/PHP residue survives in the
// Go-native output.
func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"{%", "{{", "<?", "<?php"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("inline icon must not contain %q: %q", forbidden, got)
		}
	}
}

// TestRenderDeterministic asserts the static fragment is byte-identical across
// repeated calls (no hidden state, no injection surface).
func TestRenderDeterministic(t *testing.T) {
	first := renderString(t)
	for i := 0; i < 3; i++ {
		if got := renderString(t); got != first {
			t.Fatalf("render is not deterministic: call %d differs", i+2)
		}
	}
}

// TestComponentIdentity asserts the icon metadata matches the v11
// component_icon.twig include arguments.
func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.Name != "icon-user-plus" {
		t.Fatalf("Name = %q, want icon-user-plus", m.Name)
	}
	if m.Component != "member_hub_menu" {
		t.Fatalf("Component = %q, want member_hub_menu", m.Component)
	}
	if m.Category != "member" {
		t.Fatalf("Category = %q, want member", m.Category)
	}
	if m.Mode != "inline" {
		t.Fatalf("Mode = %q, want inline", m.Mode)
	}
	if m.Path != "page-builder-kit/components/member/member_hub_menu/icons/icon-user-plus.inline.twig" {
		t.Fatalf("Path = %q", m.Path)
	}
}

// TestSchemaEmpty asserts the icon declares no props (no component.json exists
// for icons; the designer-inert SVG has nothing configurable).
func TestSchemaEmpty(t *testing.T) {
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema = %v, want empty (icon has no props)", s)
	}
}
