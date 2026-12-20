package checkininline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/user_member_hub/icons/checkin.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<rect x="8" y="10" width="32" height="31" rx="4" stroke="currentColor" stroke-width="3"/>
<path d="M15 6v8M33 6v8M8 19h32M17 29l4 4 10-10" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>
`

// v11Rect is the single <rect> child (the rounded calendar body), byte-exact.
const v11Rect = `<rect x="8" y="10" width="32" height="31" rx="4" stroke="currentColor" stroke-width="3"/>`

// v11PathD is the single <path> d attribute: four subpaths in one path element
// (left riser, right riser, month divider, then the check mark), byte-exact.
const v11PathD = "M15 6v8M33 6v8M8 19h32M17 29l4 4 10-10"

// v11Path is the full single <path> child, byte-exact.
const v11Path = `<path d="M15 6v8M33 6v8M8 19h32M17 29l4 4 10-10" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>`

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
// body verbatim (structure, attributes, rect geometry and path d data, modulo
// trailing whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Inline) {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", normalize(got), normalize(v11Inline))
	}
}

// TestRenderRectMatchesV11 asserts the single <rect> child (the rounded
// calendar body) is byte-identical to v11, including attribute order
// (x, y, width, height, rx).
func TestRenderRectMatchesV11(t *testing.T) {
	got := renderString(t)
	if !strings.Contains(got, v11Rect) {
		t.Fatalf("rect %q missing from render: %q", v11Rect, got)
	}
	if strings.Count(got, "<rect ") != 1 {
		t.Fatalf("rect count = %d, want 1", strings.Count(got, "<rect "))
	}
}

// TestRenderPathMatchesV11 asserts the single <path> child is byte-identical to
// v11, and that its d carries exactly the four subpaths in document order.
func TestRenderPathMatchesV11(t *testing.T) {
	got := renderString(t)
	if !strings.Contains(got, v11Path) {
		t.Fatalf("path %q missing from render: %q", v11Path, got)
	}
	if !strings.Contains(got, `d="`+v11PathD+`"`) {
		t.Fatalf("path d=%q missing from render", v11PathD)
	}
	if strings.Count(got, "<path ") != 1 {
		t.Fatalf("path count = %d, want 1", strings.Count(got, "<path "))
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes, exactly one <rect> child and
// exactly one <path> child (no wrapper, no extra elements).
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
	if pathCount != 1 {
		t.Fatalf("path child count = %d, want 1", pathCount)
	}
	if rectCount != 1 {
		t.Fatalf("rect child count = %d, want 1", rectCount)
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
	// The checkin glyph is stroke-only on its children, not on the root.
	if _, ok := svgAttrs["stroke"]; ok {
		t.Fatalf("svg root must not carry a stroke attribute (stroke lives on children): %v", svgAttrs)
	}
	if _, ok := svgAttrs["stroke-width"]; ok {
		t.Fatalf("svg root must not carry a stroke-width attribute (stroke-width lives on children): %v", svgAttrs)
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
// the SVG fragment; the ts-icon <span>/<img> wrapper, <a> link and label belong
// to component_icon.twig / the user_member_hub template (different pieces), not
// this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>", "<a ", "<a>", "pb-member-hub", "data-component"} {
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
	if m.Name != "checkin" {
		t.Fatalf("Name = %q, want checkin", m.Name)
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
	if m.Path != "page-builder-kit/components/member/user_member_hub/icons/checkin.inline.twig" {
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
