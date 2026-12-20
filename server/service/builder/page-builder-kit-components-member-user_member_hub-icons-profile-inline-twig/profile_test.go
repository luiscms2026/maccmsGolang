package profileinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/user_member_hub/icons/profile.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion). Note
// the v11 source has the <path>/<circle> children at column 0 (no leading
// indentation), unlike the 24x24 icons in this set which indent children.
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M24 6 28.5 10l6.2-.2 2.1 5.8 5.2 3.2-2.1 5.8 2.1 5.8-5.2 3.2-2.1 5.8-6.2-.2L24 43l-4.5-4.6-6.2.2-2.1-5.8L6 29.6l2.1-5.8L6 18l5.2-3.2 2.1-5.8 6.2.2L24 6Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<circle cx="24" cy="24" r="4" stroke="currentColor" stroke-width="3"/>
</svg>
`

// v11Path is the single <path> d attribute (the eight-pointed diamond/gear
// badge outline).
var v11Path = "M24 6 28.5 10l6.2-.2 2.1 5.8 5.2 3.2-2.1 5.8 2.1 5.8-5.2 3.2-2.1 5.8-6.2-.2L24 43l-4.5-4.6-6.2.2-2.1-5.8L6 29.6l2.1-5.8L6 18l5.2-3.2 2.1-5.8 6.2.2L24 6Z"

// v11Circle is the single <circle> element's attributes, in v11 order (the
// centered dot).
var v11Circle = map[string]string{
	"cx": "24",
	"cy": "24",
	"r":  "4",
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
// body verbatim (structure, attributes and path/circle data, modulo trailing
// whitespace per line).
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
	if !strings.Contains(got, `d="`+v11Path+`"`) {
		t.Fatalf("path d=%q missing from render", v11Path)
	}
	if strings.Count(got, "<path ") != 1 {
		t.Fatalf("path count = %d, want 1", strings.Count(got, "<path "))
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

// TestStrokeOnChildrenNotRoot is the parity boundary specific to this glyph:
// stroke/stroke-width live on each child element (not on the root <svg>), the
// path uses stroke-linejoin="round" with no stroke-linecap, and the root carries
// no stroke attributes at all.
func TestStrokeOnChildrenNotRoot(t *testing.T) {
	got := renderString(t)
	for _, child := range []string{`<path `, `<circle `} {
		idx := strings.Index(got, child)
		if idx < 0 {
			t.Fatalf("child %q not found", child)
		}
	}
	// each child must carry its own stroke/currentColor + stroke-width=3.
	for _, want := range []string{`stroke="currentColor"`, `stroke-width="3"`} {
		if c := strings.Count(got, want); c != 2 {
			t.Fatalf("attr %q count = %d, want 2 (one per child)", want, c)
		}
	}
	if !strings.Contains(got, `stroke-linejoin="round"`) {
		t.Fatalf("path stroke-linejoin missing from render: %q", got)
	}
	if strings.Contains(got, "stroke-linecap") {
		t.Fatalf("this glyph must not carry stroke-linecap: %q", got)
	}
	// the root <svg> must not carry stroke or stroke-width attributes.
	root := got[:strings.Index(got, ">")+1]
	for _, forbidden := range []string{`stroke=`, `stroke-width=`} {
		if strings.Contains(root, forbidden) {
			t.Fatalf("root <svg> must not carry %q: %q", forbidden, root)
		}
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes and exactly one <path> + one
// <circle> child (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount    int
		pathCount   int
		circleCount int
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
		default:
			t.Fatalf("unexpected element %q in icon fragment", start.Name.Local)
		}
	}
	if svgCount != 1 {
		t.Fatalf("svg root count = %d, want 1", svgCount)
	}
	if pathCount != 1 {
		t.Fatalf("path child count = %d, want 1", pathCount)
	}
	if circleCount != 1 {
		t.Fatalf("circle child count = %d, want 1", circleCount)
	}
	wantAttrs := map[string]string{
		"focusable": "false",
		"viewBox":   "0 0 48 48",
		"fill":      "none",
	}
	for k, want := range wantAttrs {
		if svgAttrs[k] != want {
			t.Fatalf("svg attr %s = %q, want %q", k, svgAttrs[k], want)
		}
	}
	if svgAttrs["xmlns"] != "http://www.w3.org/2000/svg" {
		t.Fatalf("svg xmlns = %q, want svg namespace", svgAttrs["xmlns"])
	}
	if _, ok := svgAttrs["stroke"]; ok {
		t.Fatalf("svg root must not carry stroke (it lives on children): %q", svgAttrs["stroke"])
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
// the SVG fragment; the ts-icon <span>/<img> wrapper, the user_member_hub
// hero/quick/menu markup and its labels belong to component_icon.twig / the
// owning component's template (different pieces), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>", "<nav", "<ul", "<a ", "<div", "pb-member", "user_member_hub", "data-lang"} {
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
	if m.Name != "profile" {
		t.Fatalf("Name = %q, want profile", m.Name)
	}
	if m.Component != "user_member_hub" {
		t.Fatalf("Component = %q, want user_member_hub", m.Component)
	}
	if m.Category != "member" {
		t.Fatalf("Category = %q, want member", m.Category)
	}
	if m.Mode != "inline" {
		t.Fatalf("Mode = %q, want inline", m.Mode)
	}
	if m.Path != "page-builder-kit/components/member/user_member_hub/icons/profile.inline.twig" {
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
