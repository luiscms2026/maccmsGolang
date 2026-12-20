package coinsinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/user_member_hub/icons/coins.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<circle cx="16" cy="16" r="12" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
<path d="M36.18 20.74A12 12 0 1 1 20.68 36" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
<path d="M14 12h2v8" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
<path d="m33.42 27.76 1.4 1.42-5.64 5.64" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>
`

// v11CircleAttrs is the single <circle> child's attributes (the back coin).
var v11CircleAttrs = map[string]string{
	"cx": "16",
	"cy": "16",
	"r":  "12",
}

// v11Paths are the three <path> d attributes, in document order (the back-coin
// rim arc, the "$"-style stroke, and the two front-coin chevrons).
var v11Paths = []string{
	"M36.18 20.74A12 12 0 1 1 20.68 36",
	"M14 12h2v8",
	"m33.42 27.76 1.4 1.42-5.64 5.64",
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
// body verbatim (structure, attributes, circle and path d data, modulo trailing
// whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Inline) {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", normalize(got), normalize(v11Inline))
	}
}

// TestRenderCircleMatchesV11 asserts the single <circle> child carries the
// byte-identical cx/cy/r attributes.
func TestRenderCircleMatchesV11(t *testing.T) {
	got := renderString(t)
	for k, want := range v11CircleAttrs {
		if !strings.Contains(got, ` `+k+`="`+want+`"`) {
			t.Fatalf("circle attr %s=%q missing from render: %q", k, want, got)
		}
	}
	if strings.Count(got, "<circle ") != 1 {
		t.Fatalf("circle count = %d, want 1", strings.Count(got, "<circle "))
	}
}

// TestRenderPathsMatchV11 asserts each of the three <path> d attributes is
// byte-identical to v11, in document order.
func TestRenderPathsMatchV11(t *testing.T) {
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

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes, exactly one <circle> child
// and exactly three <path> children (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount    int
		circleCount int
		pathCount   int
		svgAttrs    = map[string]string{}
		circleAttrs = map[string]string{}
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
		case "circle":
			circleCount++
			for _, a := range start.Attr {
				circleAttrs[a.Name.Local] = a.Value
			}
		case "path":
			pathCount++
		default:
			t.Fatalf("unexpected element %q in icon fragment", start.Name.Local)
		}
	}
	if svgCount != 1 {
		t.Fatalf("svg root count = %d, want 1", svgCount)
	}
	if circleCount != 1 {
		t.Fatalf("circle child count = %d, want 1", circleCount)
	}
	if pathCount != len(v11Paths) {
		t.Fatalf("path child count = %d, want %d", pathCount, len(v11Paths))
	}
	// Root carries only focusable/xmlns/viewBox/fill; unlike the 24x24 icons
	// this 48x48 glyph keeps the stroke presentation on each child.
	wantSvgAttrs := map[string]string{
		"focusable": "false",
		"viewBox":   "0 0 48 48",
		"fill":      "none",
	}
	for k, want := range wantSvgAttrs {
		if svgAttrs[k] != want {
			t.Fatalf("svg attr %s = %q, want %q", k, svgAttrs[k], want)
		}
	}
	if svgAttrs["xmlns"] != "http://www.w3.org/2000/svg" {
		t.Fatalf("svg xmlns = %q, want svg namespace", svgAttrs["xmlns"])
	}
	for k, want := range v11CircleAttrs {
		if circleAttrs[k] != want {
			t.Fatalf("circle attr %s = %q, want %q", k, circleAttrs[k], want)
		}
	}
}

// TestRenderStrokeOnChildrenOnly is the fidelity negative for this glyph:
// unlike the 24x24 member_hub_menu icon-coins glyph (which puts stroke attrs on
// the <svg> root), the user_member_hub coins 48x48 glyph keeps them on each
// <circle>/<path>, so the root must not carry any stroke-* attribute.
func TestRenderStrokeOnChildrenOnly(t *testing.T) {
	got := renderString(t)
	rootTag := got[:strings.Index(got, ">")+1]
	for _, attr := range []string{"stroke", "stroke-width", "stroke-linecap", "stroke-linejoin"} {
		if strings.Contains(rootTag, attr+"=") {
			t.Fatalf("svg root must not carry %q: %q", attr, rootTag)
		}
	}
	for _, el := range []string{"<circle", "<path"} {
		if !strings.Contains(got, el) {
			t.Fatalf("fragment must contain %s children: %q", el, got)
		}
	}
	// The full body carries exactly four stroke presentations (one per child).
	if got2 := strings.Count(got, `stroke="currentColor"`); got2 != 4 {
		t.Fatalf("stroke=currentColor count = %d, want 4 (one per child)", got2)
	}
	if got2 := strings.Count(got, `stroke-width="3"`); got2 != 4 {
		t.Fatalf("stroke-width=3 count = %d, want 4", got2)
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
// the SVG fragment; the ts-icon <span>/<img> wrapper and the user_member_hub
// hero/stats/menu markup belong to component_icon.twig / the user_member_hub
// template (different pieces), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>", "pb-member-hub", "data-component"} {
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
	if m.Name != "coins" {
		t.Fatalf("Name = %q, want coins", m.Name)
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
	if m.Path != "page-builder-kit/components/member/user_member_hub/icons/coins.inline.twig" {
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
