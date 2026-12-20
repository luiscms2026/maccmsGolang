// Package spacer implements the Page Builder kit component "spacer" (v11
// page-builder-kit/components/layout/spacer), the Go-native counterpart of its
// template.twig plus the component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/layout/spacer/template.twig
//   - schema:    page-builder-kit/components/layout/spacer/component.json
//   - fixture:   page-builder-kit/components/layout/spacer/fixtures/default.json
//   - styles:    page-builder-kit/components/layout/spacer/style.css
//   - script:    page-builder-kit/components/layout/spacer/script.js
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props/Schema, component.json
// "props"), the component.json-equivalent metadata (Component()), and the Go
// html/template render entrypoint (Render) reproducing the v11 markup: a single
// block-level spacer element
//
//	<div class="pb-spacer" style="height: 24px;"></div>
//
// with the height driven by the size prop.
//
// Faithful to the v11 template:
//   - size = props.size|default('md'): an empty/absent size resolves to "md"
//     (Twig's default filter falls back on empty and undefined alike);
//   - heights = {sm:12px, md:24px, lg:48px}: the three declared enum values map
//     to fixed pixel heights;
//   - heights[size]|default('24px'): an unknown size falls back to 24px — the
//     same height as "md" — so the component never emits an arbitrary or
//     unvalidated length. Every emitted height is therefore one of the three
//     fixed tokens (12px/24px/48px); there is no untrusted CSS length to
//     escape.
//
// v11 note (preserved, not "fixed"). The peer style.css also defines
// .pb-spacer[data-size="sm|md|lg"] rules and a <=720px media query that shrinks
// the large spacer, but template.twig never emits a data-size attribute and the
// inline style height always wins. The data-size rules are therefore dead in
// v11; this package reproduces the template faithfully (inline height only) and
// catalogues the stylesheet in the component.json metadata without bundling it.
//
// Out of scope (integrator / other component tasks). The component id and the
// sanitizer-side props schema already live in
// server/service/builder/pagebuilder (knownComponentIDs +
// componentSchemas["spacer"] in kitdata.go, scaffoldDefaults["spacer"] in
// scaffold_defaults.go); this package is the render/schema twin and touches no
// shared registry, route, menu, migration or sanitizer. style.css / script.js
// are peer static assets, never executed server-side and not embedded here.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they build and test in a
// --network none container with GOPROXY=off.
package spacer
