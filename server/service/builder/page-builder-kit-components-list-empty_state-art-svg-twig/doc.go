// Package artsvg implements the Page Builder kit illustration fragment
// "empty_state art" (空态插画), the Go-native counterpart of the v11
// themeable empty illustration file
// page-builder-kit/components/list/empty_state/art.svg.twig.
//
// v11 reference (read-only PHP, not executed):
//   - fragment:      page-builder-kit/components/list/empty_state/art.svg.twig
//   - component:     page-builder-kit/components/list/empty_state/component.json
//     (id "empty_state", category "list", props.illustration enum svg|image
//     default "svg", props.show_art boolean default true, props.image image);
//   - consumer:      page-builder-kit/components/list/empty_state/template.twig
//     inlines this exact SVG body in its `{% if illustration == 'svg' %}`
//     branch (the "svg" illustration variant), wrapped in
//     `<div class="pb-empty-state__art" aria-hidden="true">`. The "image"
//     variant renders an <img class="pb-empty-state__img"> instead.
//
// The v11 art.svg.twig is a fixed SVG: it has no {{ }} interpolation and no
// component.json of its own — the colors are "themeable" purely through CSS
// custom properties (var(--c-accent) and color-mix(in srgb, var(--c-accent)
// N%, fallback)), which resolve in the browser against the page tokens. The
// single-line Twig comment `{# Themeable empty illustration — colors follow
// --c-accent #}` produces no output, so the Go render is the bare <svg>
// fragment.
//
// Scope. This package owns exactly one illustration fragment (组件不等于整站):
// the static themeable SVG body rendered for the empty_state illustration
// "svg" variant, plus the fragment identity metadata (Component) and the props
// schema (Schema). Like an icon fragment, it has no component.json and no
// designer-configurable props — the props that select it (illustration,
// show_art, image) belong to the empty_state component's template.twig (a
// separate F task) and already live in pagebuilder/kitdata.go's
// componentSchemas["empty_state"]. Therefore Schema is empty by construction
// and Render emits a fixed SVG with no dynamic interpolation, hence no escaping
// surface.
//
// Faithful to the v11 fragment:
//   - a 200x200 "empty browser card" illustration: a folded document/card with
//     a dark screen, two eyes and a smile, an accent title bar and two soft
//     accent bars, floating decoration dots and two leaf/cloud shapes, all in
//     document order with d/attribute values byte-identical to v11;
//   - root attributes class="pb-empty-state__svg", xmlns, viewBox="0 0 200
//     200", width="160", height="160", role="img", aria-hidden="true",
//     focusable="false";
//   - themeable fills: the accent-colored shapes use var(--c-accent) and
//     color-mix(in srgb, var(--c-accent) N%, fallback), while the screen/eye
//     strokes use fixed #111827 / #1f2329 — byte-identical to v11.
//
// Out of scope (integrator / shared infrastructure). The "image" illustration
// variant (<img class="pb-empty-state__img">), the wrapping
// <div class="pb-empty-state__art"> with the show_art/illustration/preset
// branching, the title/hint/cta rows and the component.json props all live in
// the empty_state template.twig component (a different F task). The separate
// shared fragment page-builder-kit/shared/empty_state_art.twig (which adds the
// status-page__art-svg class and uses --c-accent-soft/--c-link-soft/
// --c-accent-tint/--c-text tokens) is another piece and is not reproduced here.
// The component is not wired into any shared registry, route, menu or the
// pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with
// GOPROXY=off.
package artsvg
