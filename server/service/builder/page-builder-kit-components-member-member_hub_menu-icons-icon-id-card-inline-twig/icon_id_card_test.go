package iconidcardinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/member_hub_menu/icons/icon-id-card.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 10h2"/>
  <path d="M16 14h2"/>
  <path d="M6.17 15a3 3 0 0 1 5.66 0"/>
  <circle cx="9" cy="11" r="2"/>
  <rect x="2" y="5" width="20" height="14" rx="2"/>
</svg>
`

// v11Paths are the three <path> d attributes, in document order (the two
// right-edge contact-line dashes, then the person bust arc).
var v11Paths = []string{
	"M16 10h2",
	"M16 14h2",
	"M6.17 15a3 3 0 0 1 5.66 0",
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

// shape is one decoded child element (path, circle or rect) with its
// attributes.
type shape struct {
	name  string
	attrs map[string]string
}

// decodeShapes tokenizes the rendered SVG and returns the child elements in
// document order (their local name and attribute map), proving both the
// element sequence and the per-element geometry match v11 exactly.
func decodeShapes(t *testing.T) []shape {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var out []shape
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
		if start.Name.Local == "svg" {
			continue
		}
		attrs := map[string]string{}
		for _, a := range start.Attr {
			attrs[a.Name.Local] = a.Value
		}
		out = append(out, shape{name: start.Name.Local, attrs: attrs})
	}
	return out
}

// TestRenderExactMarkup asserts the rendered fragment matches the v11 inline
// body verbatim (structure, attributes and path geometry, modulo trailing
// whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Inline) {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", normalize(got), normalize(v11Inline))
	}
}

// TestRenderShapesMatchV11 asserts the element sequence is exactly
// path,path,path,circle,rect and each shape's attributes are byte-identical to
// v11, in document order.
func TestRenderShapesMatchV11(t *testing.T) {
	shapes := decodeShapes(t)
	wantNames := []string{"path", "path", "path", "circle", "rect"}
	if len(shapes) != len(wantNames) {
		t.Fatalf("shape count = %d, want %d (%v)", len(shapes), len(wantNames), wantNames)
	}
	for i, want := range wantNames {
		if shapes[i].name != want {
			t.Fatalf("shape[%d] = %q, want %q", i, shapes[i].name, want)
		}
	}
	for i, want := range v11Paths {
		if got := shapes[i].attrs["d"]; got != want {
			t.Fatalf("path[%d] d = %q, want %q", i, got, want)
		}
	}
	if got := shapes[3].attrs; got["cx"] != "9" || got["cy"] != "11" || got["r"] != "2" {
		t.Fatalf("circle attrs = %v, want cx=9 cy=11 r=2", got)
	}
	if got := shapes[4].attrs; got["x"] != "2" || got["y"] != "5" || got["width"] != "20" || got["height"] != "14" || got["rx"] != "2" {
		t.Fatalf("rect attrs = %v, want x=2 y=5 width=20 height=14 rx=2", got)
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes and exactly three <path> +
// one <circle> + one <rect> children (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount    int
		pathCount   int
		circleCount int
		rectCount   int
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
		case "rect":
			rectCount++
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
	if rectCount != 1 {
		t.Fatalf("rect child count = %d, want 1", rectCount)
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
// the SVG fragment; the ts-icon <span>/<img> wrapper belongs to
// component_icon.twig (a different shared piece), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>"} {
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
	if m.Name != "icon-id-card" {
		t.Fatalf("Name = %q, want icon-id-card", m.Name)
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
	if m.Path != "page-builder-kit/components/member/member_hub_menu/icons/icon-id-card.inline.twig" {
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
