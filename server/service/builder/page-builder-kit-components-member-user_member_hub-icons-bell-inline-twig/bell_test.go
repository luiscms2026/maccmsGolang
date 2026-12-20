package bellinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/user_member_hub/icons/bell.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M12 32h24l-2.5-4V20a9.5 9.5 0 0 0-19 0v8L12 32Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<path d="M20 37a4 4 0 0 0 8 0" stroke="currentColor" stroke-width="3" stroke-linecap="round"/>
</svg>
`

// v11Paths are the two <path> d attributes, in document order (the
// "notification bell" glyph: bell bowl, then clapper).
var v11Paths = []string{
	"M12 32h24l-2.5-4V20a9.5 9.5 0 0 0-19 0v8L12 32Z",
	"M20 37a4 4 0 0 0 8 0",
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

// TestRenderPathsMatchV11 asserts each of the two <path> d attributes is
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
// one <svg> root carrying the expected attributes and exactly two <path>
// children (no wrapper, no extra elements). The root is a 48x48 viewBox with
// fill=none and no stroke/linecap/linejoin (those live on the paths).
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount   int
		pathCount  int
		svgAttrs   = map[string]string{}
		pathAttrs  = []map[string]string{}
		pathOrders []string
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
			attrs := map[string]string{}
			for _, a := range start.Attr {
				attrs[a.Name.Local] = a.Value
			}
			pathAttrs = append(pathAttrs, attrs)
			pathOrders = append(pathOrders, attrs["d"])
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

	// The 48x48 user_member_hub bell keeps stroke/linecap/linejoin on each
	// path, not on the root (unlike the 24x24 member_hub_menu icon-bell).
	for _, forbidden := range []string{"stroke", "stroke-width", "stroke-linecap", "stroke-linejoin"} {
		if _, ok := svgAttrs[forbidden]; ok {
			t.Fatalf("svg root must not carry %s (owned by paths): %q", forbidden, svgAttrs[forbidden])
		}
	}

	// Both paths: stroke=currentColor, stroke-width=3.
	// Path 0 (bowl) carries stroke-linejoin, path 1 (clapper) stroke-linecap.
	for i, attrs := range pathAttrs {
		if attrs["stroke"] != "currentColor" {
			t.Fatalf("path[%d] stroke = %q, want currentColor", i, attrs["stroke"])
		}
		if attrs["stroke-width"] != "3" {
			t.Fatalf("path[%d] stroke-width = %q, want 3", i, attrs["stroke-width"])
		}
		if attrs["d"] != v11Paths[i] {
			t.Fatalf("path[%d] d = %q, want %q", i, attrs["d"], v11Paths[i])
		}
	}
	if pathAttrs[0]["stroke-linejoin"] != "round" {
		t.Fatalf("path[0] stroke-linejoin = %q, want round", pathAttrs[0]["stroke-linejoin"])
	}
	if _, ok := pathAttrs[0]["stroke-linecap"]; ok {
		t.Fatalf("path[0] must not carry stroke-linecap: %q", pathAttrs[0]["stroke-linecap"])
	}
	if pathAttrs[1]["stroke-linecap"] != "round" {
		t.Fatalf("path[1] stroke-linecap = %q, want round", pathAttrs[1]["stroke-linecap"])
	}
	if _, ok := pathAttrs[1]["stroke-linejoin"]; ok {
		t.Fatalf("path[1] must not carry stroke-linejoin: %q", pathAttrs[1]["stroke-linejoin"])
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
// the SVG fragment; the ts-icon <span>/<img> wrapper, <a>/quick-nav/menu markup
// and the user_member_hub hero chrome belong to component_icon.twig / the
// user_member_hub template (different pieces), not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<span", "<img", "ts-icon", "</span>", "<a ", "pb-member-hub", "data-component"} {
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
	if m.Name != "bell" {
		t.Fatalf("Name = %q, want bell", m.Name)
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
	if m.Path != "page-builder-kit/components/member/user_member_hub/icons/bell.inline.twig" {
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
