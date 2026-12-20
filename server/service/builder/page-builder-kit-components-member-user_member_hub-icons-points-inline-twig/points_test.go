package pointsinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/user_member_hub/icons/points.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion). Note
// the 48x48 viewBox and per-path stroke attributes: the stroke is NOT set on
// the root, and the two paths carry different stroke-linejoin/stroke-linecap.
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M10 13h20a4 4 0 0 1 4 4v21H14a4 4 0 0 1-4-4V13Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<path d="M34 18h4a4 4 0 0 1 4 4v16H14M18 22h10M18 29h7" stroke="currentColor" stroke-width="3" stroke-linecap="round"/>
</svg>
`

// v11Paths are the two <path> d attributes, in document order (the back
// receipt/page and the front receipt/page with the three text lines).
var v11Paths = []string{
	"M10 13h20a4 4 0 0 1 4 4v21H14a4 4 0 0 1-4-4V13Z",
	"M34 18h4a4 4 0 0 1 4 4v16H14M18 22h10M18 29h7",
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
// body verbatim (structure, attributes, and both path d data, modulo trailing
// whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Inline) {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", normalize(got), normalize(v11Inline))
	}
}

// TestRenderPathsMatchV11 asserts each of the two <path> d attributes is
// byte-identical to v11, in document order, and that no <circle> child exists.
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
	if strings.Contains(got, "<circle") {
		t.Fatalf("points icon must not contain a circle: %q", got)
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes, and exactly two <path>
// children (no wrapper, no extra elements).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount  int
		pathCount int
		svgAttrs  = map[string]string{}
		pathAttrs = []map[string]string{}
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
			m := map[string]string{}
			for _, a := range start.Attr {
				m[a.Name.Local] = a.Value
			}
			pathAttrs = append(pathAttrs, m)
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
	for k, want := range map[string]string{
		"focusable": "false",
		"viewBox":   "0 0 48 48",
		"fill":      "none",
	} {
		if svgAttrs[k] != want {
			t.Fatalf("svg attr %s = %q, want %q", k, svgAttrs[k], want)
		}
	}
	if svgAttrs["xmlns"] != "http://www.w3.org/2000/svg" {
		t.Fatalf("svg xmlns = %q, want svg namespace", svgAttrs["xmlns"])
	}
	// The stroke is per-path in v11, never on the root.
	for _, k := range []string{"stroke", "stroke-width", "stroke-linecap", "stroke-linejoin"} {
		if _, ok := svgAttrs[k]; ok {
			t.Fatalf("svg root must not carry %q (stroke is per-path): %q", k, svgAttrs[k])
		}
	}
}

// TestRenderPathAttributes asserts the per-path stroke attributes match v11:
// the first path has stroke-linejoin="round" (no stroke-linecap), the second
// has stroke-linecap="round" (no stroke-linejoin), both stroke-width 3.
func TestRenderPathAttributes(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var paths []map[string]string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("svg is not well-formed XML: %v", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "path" {
			continue
		}
		m := map[string]string{}
		for _, a := range start.Attr {
			m[a.Name.Local] = a.Value
		}
		paths = append(paths, m)
	}
	if len(paths) != 2 {
		t.Fatalf("path count = %d, want 2", len(paths))
	}
	for i, p := range paths {
		if p["stroke"] != "currentColor" {
			t.Fatalf("path[%d] stroke = %q, want currentColor", i, p["stroke"])
		}
		if p["stroke-width"] != "3" {
			t.Fatalf("path[%d] stroke-width = %q, want 3", i, p["stroke-width"])
		}
	}
	if paths[0]["stroke-linejoin"] != "round" {
		t.Fatalf("path[0] stroke-linejoin = %q, want round", paths[0]["stroke-linejoin"])
	}
	if _, ok := paths[0]["stroke-linecap"]; ok {
		t.Fatalf("path[0] must not carry stroke-linecap: %q", paths[0]["stroke-linecap"])
	}
	if paths[1]["stroke-linecap"] != "round" {
		t.Fatalf("path[1] stroke-linecap = %q, want round", paths[1]["stroke-linecap"])
	}
	if _, ok := paths[1]["stroke-linejoin"]; ok {
		t.Fatalf("path[1] must not carry stroke-linejoin: %q", paths[1]["stroke-linejoin"])
	}
}

// TestRenderFocusableFalse is the inline-variant boundary: the inline fragment
// carries focusable="false" (the .svg img/current variant omits it).
func TestRenderFocusableFalse(t *testing.T) {
	if got := renderString(t); !strings.Contains(got, `focusable="false"`) {
		t.Fatalf("inline icon must carry focusable=\"false\": %q", got)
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
	if m.Name != "points" {
		t.Fatalf("Name = %q, want points", m.Name)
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
	if m.Path != "page-builder-kit/components/member/user_member_hub/icons/points.inline.twig" {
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
