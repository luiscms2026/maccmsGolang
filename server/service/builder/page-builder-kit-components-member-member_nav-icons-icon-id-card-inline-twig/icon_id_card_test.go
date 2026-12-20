package iconidcardinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/member_nav/icons/icon-id-card.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 10h2"/>
  <path d="M16 14h2"/>
  <path d="M6.17 15a3 3 0 0 1 5.66 0"/>
  <circle cx="9" cy="11" r="2"/>
  <rect x="2" y="5" width="20" height="14" rx="2"/>
</svg>
`

// v11Paths are the three <path> d attributes, in document order (the "ID card
// with person" glyph: the two right-hand text lines, then the chin arc).
var v11Paths = []string{
	"M16 10h2",
	"M16 14h2",
	"M6.17 15a3 3 0 0 1 5.66 0",
}

// v11Circle is the single <circle> child (the head), as raw XML.
const v11Circle = `<circle cx="9" cy="11" r="2"/>`

// v11Rect is the single <rect> child (the card border), as raw XML.
const v11Rect = `<rect x="2" y="5" width="20" height="14" rx="2"/>`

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

// TestRenderCircleRectMatchV11 asserts the single <circle> (head) and single
// <rect> (card border) children are byte-identical to v11.
func TestRenderCircleRectMatchV11(t *testing.T) {
	got := renderString(t)
	if !strings.Contains(got, v11Circle) {
		t.Fatalf("circle %q missing from render", v11Circle)
	}
	if !strings.Contains(got, v11Rect) {
		t.Fatalf("rect %q missing from render", v11Rect)
	}
	if strings.Count(got, "<circle ") != 1 {
		t.Fatalf("circle count = %d, want 1", strings.Count(got, "<circle "))
	}
	if strings.Count(got, "<rect ") != 1 {
		t.Fatalf("rect count = %d, want 1", strings.Count(got, "<rect "))
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes and exactly three <path>,
// one <circle> and one <rect> children (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount   int
		pathCount  int
		circleCnt  int
		rectCnt    int
		svgAttrs   = map[string]string{}
		orderCheck []string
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
			orderCheck = append(orderCheck, "path")
		case "circle":
			circleCnt++
			orderCheck = append(orderCheck, "circle")
		case "rect":
			rectCnt++
			orderCheck = append(orderCheck, "rect")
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
	if circleCnt != 1 {
		t.Fatalf("circle child count = %d, want 1", circleCnt)
	}
	if rectCnt != 1 {
		t.Fatalf("rect child count = %d, want 1", rectCnt)
	}
	// Document order must be the v11 order: three paths, then circle, then rect.
	wantOrder := []string{"path", "path", "path", "circle", "rect"}
	if len(orderCheck) != len(wantOrder) {
		t.Fatalf("child order = %v, want %v", orderCheck, wantOrder)
	}
	for i := range wantOrder {
		if orderCheck[i] != wantOrder[i] {
			t.Fatalf("child[%d] = %q, want %q (order %v)", i, orderCheck[i], wantOrder[i], wantOrder)
		}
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
// the SVG fragment; the ts-icon <span>/<img> wrapper, the <a href> nav link,
// the "资料修改" label, the is-on/aria-current active state and the
// member-nav__* classes belong to component_icon.twig / the member_nav template
// (different pieces), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>", "<a ", "member-nav", "aria-current", "is-on"} {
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
	if m.Component != "member_nav" {
		t.Fatalf("Component = %q, want member_nav", m.Component)
	}
	if m.Category != "member" {
		t.Fatalf("Category = %q, want member", m.Category)
	}
	if m.Mode != "inline" {
		t.Fatalf("Mode = %q, want inline", m.Mode)
	}
	if m.Path != "page-builder-kit/components/member/member_nav/icons/icon-id-card.inline.twig" {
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
