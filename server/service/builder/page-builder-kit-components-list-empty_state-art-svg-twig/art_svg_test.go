package artsvg

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

// v11Art is the byte-exact body of the v11
// page-builder-kit/components/list/empty_state/art.svg.twig (read-only
// reference, transcribed verbatim for the parity assertion; the single-line
// Twig comment produces no output and is not part of the rendered fragment).
const v11Art = `<svg class="pb-empty-state__svg" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 200" width="160" height="160" role="img" aria-hidden="true" focusable="false">
  <ellipse cx="100" cy="168" rx="62" ry="14" fill="color-mix(in srgb, var(--c-accent) 14%, #f3f5f7)"/>
  <circle cx="42" cy="48" r="8" fill="color-mix(in srgb, var(--c-accent) 22%, #dbe4ea)" opacity=".7"/>
  <circle cx="168" cy="56" r="10" fill="color-mix(in srgb, var(--c-accent) 35%, #ffffff)" opacity=".85"/>
  <path d="M34 72l10-16 10 16z" fill="var(--c-accent)" opacity=".55"/>
  <rect x="156" y="110" width="14" height="14" rx="3" transform="rotate(20 163 117)" fill="color-mix(in srgb, var(--c-accent) 22%, #dbe4ea)" opacity=".55"/>
  <rect x="48" y="52" width="104" height="86" rx="16" fill="color-mix(in srgb, var(--c-accent) 35%, #ffffff)"/>
  <rect x="52" y="56" width="96" height="78" rx="13" fill="var(--c-accent)"/>
  <rect x="62" y="66" width="76" height="50" rx="8" fill="#111827"/>
  <circle cx="78" cy="46" r="4" fill="#1f2329"/>
  <circle cx="122" cy="46" r="4" fill="#1f2329"/>
  <path d="M78 46c8-18 36-18 44 0" stroke="#1f2329" stroke-width="3" fill="none" stroke-linecap="round"/>
  <rect x="88" y="138" width="24" height="8" rx="3" fill="var(--c-accent)"/>
  <rect x="78" y="146" width="44" height="8" rx="4" fill="color-mix(in srgb, var(--c-accent) 35%, #ffffff)"/>
  <path d="M28 148c18-4 28 10 24 22-16 2-28-8-24-22z" fill="color-mix(in srgb, var(--c-accent) 22%, #dbe4ea)" opacity=".85"/>
  <path d="M172 148c-18-4-28 10-24 22 16 2 28-8 24-22z" fill="color-mix(in srgb, var(--c-accent) 35%, #ffffff)" opacity=".9"/>
</svg>
`

// v11Paths are the four <path> d attributes, in document order (the accent
// triangle, the screen smile, then the two leaf/cloud shapes).
var v11Paths = []string{
	"M34 72l10-16 10 16z",
	"M78 46c8-18 36-18 44 0",
	"M28 148c18-4 28 10 24 22-16 2-28-8-24-22z",
	"M172 148c-18-4-28 10-24 22 16 2 28-8 24-22z",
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

// TestRenderExactMarkup asserts the rendered fragment matches the v11
// art.svg.twig body verbatim (structure, attributes and path d data, modulo
// trailing whitespace per line).
func TestRenderExactMarkup(t *testing.T) {
	got := renderString(t)
	if normalize(got) != normalize(v11Art) {
		t.Fatalf("render differs from v11 art.svg.twig body:\n got: %q\nwant: %q", normalize(got), normalize(v11Art))
	}
}

// TestRenderPathsMatchV11 asserts each of the four <path> d attributes is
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
// one <svg> root carrying the expected child counts (1 ellipse, 4 circles, 4
// paths, 6 rects — the "empty browser card" illustration) and no wrapper or
// foreign elements.
func TestRenderWellFormedSVG(t *testing.T) {
	dec := xml.NewDecoder(strings.NewReader(renderString(t)))
	var (
		svgCount    int
		ellipseN    int
		circleN     int
		pathN       int
		rectN       int
		svgAttrs    = map[string]string{}
		foreignTags []string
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
		case "ellipse":
			ellipseN++
		case "circle":
			circleN++
		case "path":
			pathN++
		case "rect":
			rectN++
		default:
			foreignTags = append(foreignTags, start.Name.Local)
		}
	}
	if svgCount != 1 {
		t.Fatalf("svg root count = %d, want 1", svgCount)
	}
	if ellipseN != 1 {
		t.Fatalf("ellipse child count = %d, want 1", ellipseN)
	}
	if circleN != 4 {
		t.Fatalf("circle child count = %d, want 4", circleN)
	}
	if pathN != 4 {
		t.Fatalf("path child count = %d, want 4", pathN)
	}
	if rectN != 6 {
		t.Fatalf("rect child count = %d, want 6", rectN)
	}
	if len(foreignTags) != 0 {
		t.Fatalf("unexpected elements %v in art fragment", foreignTags)
	}
	if svgAttrs["xmlns"] != "http://www.w3.org/2000/svg" {
		t.Fatalf("svg xmlns = %q, want svg namespace", svgAttrs["xmlns"])
	}
}

// TestRenderRootAttributes asserts the <svg> root carries the v11 attributes
// (theme hook class pb-empty-state__svg, fixed viewBox/dimensions, and the
// role/aria/focusable accessibility contract).
func TestRenderRootAttributes(t *testing.T) {
	got := renderString(t)
	wantAttrs := map[string]string{
		`class="pb-empty-state__svg"`: `class`,
		`viewBox="0 0 200 200"`:       `viewBox`,
		`width="160"`:                 `width`,
		`height="160"`:                `height`,
		`role="img"`:                  `role`,
		`aria-hidden="true"`:          `aria-hidden`,
		`focusable="false"`:           `focusable`,
	}
	for attr, name := range wantAttrs {
		if !strings.Contains(got, attr) {
			t.Fatalf("svg root missing %s attribute %q", name, attr)
		}
	}
}

// TestRenderThemeableTokens asserts the fragment is themeable via the CSS
// custom property --c-accent and color-mix(), the v11 "colors follow
// --c-accent" contract (resolved in the browser, never server-side).
func TestRenderThemeableTokens(t *testing.T) {
	got := renderString(t)
	for _, want := range []string{"var(--c-accent)", "color-mix(in srgb, var(--c-accent)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("themeable token %q missing from render", want)
		}
	}
}

// TestRenderIsSVGVariant is the variant boundary negative: the fragment is the
// "svg" illustration; it must not emit the <img> "image" variant
// (pb-empty-state__img / <img>), which is the empty_state template.twig's
// other branch, not this fragment.
func TestRenderIsSVGVariant(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<img", "pb-empty-state__img", "decoding="} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("svg art fragment must not emit image-variant marker %q: %q", forbidden, got)
		}
	}
}

// TestRenderHasNoSharedStatusPageClass is the cross-fragment boundary negative:
// the separate shared fragment page-builder-kit/shared/empty_state_art.twig
// adds the status-page__art-svg class and uses --c-accent-soft/--c-link-soft/
// --c-accent-tint/--c-text tokens; this component's art.svg.twig must not leak
// those markers (it is a different piece).
func TestRenderHasNoSharedStatusPageClass(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"status-page__art-svg", "--c-accent-soft", "--c-link-soft", "--c-accent-tint", "var(--c-text)"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("art.svg.twig must not leak shared empty_state_art.twig marker %q: %q", forbidden, got)
		}
	}
}

// TestRenderHasNoWrapper is the component-boundary negative: the illustration
// is only the SVG fragment; the wrapping <div class="pb-empty-state__art">
// (and the title/hint/cta rows) belongs to the empty_state template.twig
// component, not this fragment.
func TestRenderHasNoWrapper(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"<div", "</div>", "pb-empty-state__art", "pb-empty-state__title", "pb-empty-state__cta"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("art fragment must not emit empty_state wrapper %q: %q", forbidden, got)
		}
	}
}

// TestRenderHasNoTemplateArtifacts asserts no Twig/PHP residue survives in the
// Go-native output.
func TestRenderHasNoTemplateArtifacts(t *testing.T) {
	got := renderString(t)
	for _, forbidden := range []string{"{%", "{{", "<?", "<?php"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("art fragment must not contain %q: %q", forbidden, got)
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

// TestComponentIdentity asserts the fragment metadata matches the v11
// component.json ownership and file path.
func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.Name != "art" {
		t.Fatalf("Name = %q, want art", m.Name)
	}
	if m.Component != "empty_state" {
		t.Fatalf("Component = %q, want empty_state", m.Component)
	}
	if m.Category != "list" {
		t.Fatalf("Category = %q, want list", m.Category)
	}
	if m.Variant != "svg" {
		t.Fatalf("Variant = %q, want svg", m.Variant)
	}
	if m.Path != "page-builder-kit/components/list/empty_state/art.svg.twig" {
		t.Fatalf("Path = %q", m.Path)
	}
}

// TestSchemaEmpty asserts the illustration fragment declares no props (no
// component.json exists for art.svg.twig; the fixed, CSS-themed SVG has
// nothing designer-configurable — the selecting props belong to the
// empty_state template.twig component).
func TestSchemaEmpty(t *testing.T) {
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema = %v, want empty (fragment has no props)", s)
	}
}
