package vipinline

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Inline is the byte-exact body of the v11
// page-builder-kit/components/member/user_member_hub/icons/vip.inline.twig
// (read-only reference, transcribed verbatim for the parity assertion).
const v11Inline = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="m24 5 5.6 11.4L42 18.2l-9 8.8 2.1 12.4L24 33.5 12.9 39.4 15 27l-9-8.8 12.4-1.8L24 5Z" stroke="currentColor" stroke-width="2.8" stroke-linejoin="round"/>
</svg>
`

// v11PathD is the single <path> d attribute, byte-identical to v11 (the
// five-pointed vip crown outline).
const v11PathD = "m24 5 5.6 11.4L42 18.2l-9 8.8 2.1 12.4L24 33.5 12.9 39.4 15 27l-9-8.8 12.4-1.8L24 5Z"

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

// TestRenderPathMatchesV11 asserts the single <path> d attribute is
// byte-identical to v11 and there is exactly one path child.
func TestRenderPathMatchesV11(t *testing.T) {
	got := renderString(t)
	if !strings.Contains(got, `d="`+v11PathD+`"`) {
		t.Fatalf("path d=%q missing from render", v11PathD)
	}
	if strings.Count(got, "<path ") != 1 {
		t.Fatalf("path count = %d, want 1", strings.Count(got, "<path "))
	}
}

// TestRenderWellFormedSVG proves the fragment is well-formed XML with exactly
// one <svg> root carrying the expected attributes and exactly one <path> child
// (no wrapper, no extra elements). The crown's stroke/stroke-width/
// stroke-linejoin live on the <path>, not on the root, so the root must not
// carry them.
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount  int
		pathCount int
		svgAttrs  = map[string]string{}
		pathAttrs = map[string]string{}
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
			for _, a := range start.Attr {
				pathAttrs[a.Name.Local] = a.Value
			}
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
	wantRoot := map[string]string{
		"focusable": "false",
		"viewBox":   "0 0 48 48",
		"fill":      "none",
	}
	for k, want := range wantRoot {
		if svgAttrs[k] != want {
			t.Fatalf("svg attr %s = %q, want %q", k, svgAttrs[k], want)
		}
	}
	if svgAttrs["xmlns"] != "http://www.w3.org/2000/svg" {
		t.Fatalf("svg xmlns = %q, want svg namespace", svgAttrs["xmlns"])
	}
	// Presentation attributes belong to the path, not the root: the crown must
	// not lift them onto the <svg> (v11 keeps them on the <path>).
	for _, forbidden := range []string{"stroke", "stroke-width", "stroke-linecap", "stroke-linejoin"} {
		if _, ok := svgAttrs[forbidden]; ok {
			t.Fatalf("svg root must not carry %q (it belongs to the <path>): %v", forbidden, svgAttrs)
		}
	}
	wantPath := map[string]string{
		"d":               v11PathD,
		"stroke":          "currentColor",
		"stroke-width":    "2.8",
		"stroke-linejoin": "round",
	}
	for k, want := range wantPath {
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
// the SVG fragment; the ts-icon <span>/<img> wrapper, the <a href> links, the
// "用户组"/"充值中心" labels and the pb-member-hub__* classes belong to
// component_icon.twig / the user_member_hub template (different pieces), not
// this fragment.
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
	if m.Name != "vip" {
		t.Fatalf("Name = %q, want vip", m.Name)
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
	if m.Path != "page-builder-kit/components/member/user_member_hub/icons/vip.inline.twig" {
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
