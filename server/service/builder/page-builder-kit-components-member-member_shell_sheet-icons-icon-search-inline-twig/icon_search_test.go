package iconsearchinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/member_shell_sheet/icons/icon-search.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none"><circle cx="10.8" cy="10.8" r="6.2" stroke="currentColor" stroke-width="1.8"/><path d="m16 16 4 4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>
`

// v11PathD is the single <path> d attribute (the search handle stroke).
const v11PathD = "m16 16 4 4"

// v11CircleAttrs are the expected attributes of the single <circle> lens.
var v11CircleAttrs = map[string]string{
	"cx":           "10.8",
	"cy":           "10.8",
	"r":            "6.2",
	"stroke":       "currentColor",
	"stroke-width": "1.8",
}

// v11PathAttrs are the expected attributes of the single <path> handle.
var v11PathAttrs = map[string]string{
	"d":              "m16 16 4 4",
	"stroke":         "currentColor",
	"stroke-width":   "1.8",
	"stroke-linecap": "round",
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
// body verbatim (structure, attributes and path d data, modulo trailing
// whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Inline) {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", normalize(got), normalize(v11Inline))
	}
}

// TestRenderShapesMatchV11 asserts the single <circle> lens and the single
// <path> handle carry byte-identical attributes to v11, in document order
// (circle then path).
func TestRenderShapesMatchV11(t *testing.T) {
	got := renderString(t)
	if !strings.Contains(got, `<circle cx="10.8" cy="10.8" r="6.2" stroke="currentColor" stroke-width="1.8"/>`) {
		t.Fatalf("circle attributes differ from v11: %q", got)
	}
	if !strings.Contains(got, `d="`+v11PathD+`"`) {
		t.Fatalf("path d=%q missing from render", v11PathD)
	}
	if strings.Count(got, "<circle ") != 1 {
		t.Fatalf("circle count = %d, want 1", strings.Count(got, "<circle "))
	}
	if strings.Count(got, "<path ") != 1 {
		t.Fatalf("path count = %d, want 1", strings.Count(got, "<path "))
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes, exactly one <circle> lens
// and exactly one <path> handle (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount    int
		circleCount int
		pathCount   int
		svgAttrs    = map[string]string{}
		circleAttrs = map[string]string{}
		pathAttrs   = map[string]string{}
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
		attrs := map[string]string{}
		for _, a := range start.Attr {
			attrs[a.Name.Local] = a.Value
		}
		switch start.Name.Local {
		case "svg":
			svgCount++
			svgAttrs = attrs
		case "circle":
			circleCount++
			circleAttrs = attrs
		case "path":
			pathCount++
			pathAttrs = attrs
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
	if pathCount != 1 {
		t.Fatalf("path child count = %d, want 1", pathCount)
	}
	wantAttrs := map[string]string{
		"focusable": "false",
		"viewBox":   "0 0 24 24",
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
	// The v11 member_shell_sheet search icon puts stroke/stroke-width on the
	// child elements, not the root — assert the root carries none of them.
	for _, absent := range []string{"stroke", "stroke-width", "stroke-linecap", "stroke-linejoin"} {
		if _, ok := svgAttrs[absent]; ok {
			t.Fatalf("svg root must not carry %q (stroke is per-element here): %v", absent, svgAttrs)
		}
	}
	for k, want := range v11CircleAttrs {
		if circleAttrs[k] != want {
			t.Fatalf("circle attr %s = %q, want %q", k, circleAttrs[k], want)
		}
	}
	for k, want := range v11PathAttrs {
		if pathAttrs[k] != want {
			t.Fatalf("path attr %s = %q, want %q", k, pathAttrs[k], want)
		}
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
	if m.Name != "icon-search" {
		t.Fatalf("Name = %q, want icon-search", m.Name)
	}
	if m.Component != "member_shell_sheet" {
		t.Fatalf("Component = %q, want member_shell_sheet", m.Component)
	}
	if m.Category != "member" {
		t.Fatalf("Category = %q, want member", m.Category)
	}
	if m.Mode != "inline" {
		t.Fatalf("Mode = %q, want inline", m.Mode)
	}
	if m.Path != "page-builder-kit/components/member/member_shell_sheet/icons/icon-search.inline.twig" {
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
