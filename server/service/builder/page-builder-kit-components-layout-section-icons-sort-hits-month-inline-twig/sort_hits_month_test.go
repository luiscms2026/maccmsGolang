package sorthitsmonthinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/layout/section/icons/sort-hits-month.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M8 2v4"/>
  <path d="M16 2v4"/>
  <rect width="18" height="18" x="3" y="4" rx="2"/>
  <path d="M3 10h18"/>
  <path d="M7 14h.01"/>
  <path d="M11 14h.01"/>
  <path d="M15 14h.01"/>
  <path d="M7 18h.01"/>
  <path d="M11 18h.01"/>
  <path d="M15 18h.01"/>
</svg>
`

// v11Paths are the <path> d attributes, in document order (the "calendar"
// glyph: two month-handle strokes, one week-grid rule, six day dots).
var v11Paths = []string{
	"M8 2v4",
	"M16 2v4",
	"M3 10h18",
	"M7 14h.01",
	"M11 14h.01",
	"M15 14h.01",
	"M7 18h.01",
	"M11 18h.01",
	"M15 18h.01",
}

// v11RectAttrs is the single <rect> (the rounded calendar card body) and its
// attribute set, which must match v11 byte-for-byte.
var v11RectAttrs = map[string]string{
	"width":  "18",
	"height": "18",
	"x":      "3",
	"y":      "4",
	"rx":     "2",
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

// TestRenderPathsMatchV11 asserts each <path> d attribute is byte-identical to
// v11, in document order.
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

// TestRenderRectMatchesV11 asserts the single <rect> (calendar card body)
// carries the exact v11 attribute set.
func TestRenderRectMatchesV11(t *testing.T) {
	got := renderString(t)
	if strings.Count(got, "<rect ") != 1 {
		t.Fatalf("rect count = %d, want 1", strings.Count(got, "<rect "))
	}
	// Locate the <rect .../> element and decode its attributes.
	dec := xml.NewDecoder(strings.NewReader(got))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("svg is not well-formed XML: %v", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "rect" {
			continue
		}
		attrs := map[string]string{}
		for _, a := range start.Attr {
			attrs[a.Name.Local] = a.Value
		}
		for k, want := range v11RectAttrs {
			if attrs[k] != want {
				t.Fatalf("rect attr %s = %q, want %q", k, attrs[k], want)
			}
		}
		return
	}
	t.Fatal("no <rect> element found")
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes, exactly nine <path> children
// and exactly one <rect> child (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount  int
		pathCount int
		rectCount int
		svgAttrs  = map[string]string{}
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
// the SVG fragment; the ts-icon <span>/<img> wrapper, the sort <a> link and the
// direction indicator belong to sec_head.twig/component_icon.twig (shared
// pieces), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "<a ", "ts-icon", "</span>", "bili-sec__sort"} {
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
	if m.Name != "sort-hits-month" {
		t.Fatalf("Name = %q, want sort-hits-month", m.Name)
	}
	if m.Component != "section" {
		t.Fatalf("Component = %q, want section", m.Component)
	}
	if m.Category != "layout" {
		t.Fatalf("Category = %q, want layout", m.Category)
	}
	if m.Mode != "inline" {
		t.Fatalf("Mode = %q, want inline", m.Mode)
	}
	if m.Path != "page-builder-kit/components/layout/section/icons/sort-hits-month.inline.twig" {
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
