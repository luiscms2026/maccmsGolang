// Package grid implements the Page Builder kit component "grid"
// (响应式网格布局), the Go-native counterpart of the v11 component
// page-builder-kit/components/layout/grid/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/layout/grid/template.twig
//   - props schema: page-builder-kit/components/layout/grid/component.json
//   - styles:       page-builder-kit/components/layout/grid/style.css
//   - script:       page-builder-kit/components/layout/grid/script.js
//   - fixture:      page-builder-kit/components/layout/grid/fixtures/default.json
//   - shared block: page_builder/block.twig (the generic child dispatcher the
//     grid includes once per slots.children entry)
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/peer_styles/assets)
//     and the props schema (variant enum + min string) with the component.json
//     defaults, plus the component.json-equivalent Meta;
//   - NormalizeProps, which applies the v11 `|default(...)` chain without
//     mutating the input, and Validate, the strict schema half (unknown variant
//     is rejected);
//   - Render, which executes a restricted Go html/template producing the
//     responsive grid fragment: the `bili-rankmods pb-grid--rankmods` wrapper
//     (each child wrapped in a `bili-rankmods__item` cell) for variant
//     "rankmods", or the `pb-grid--auto` wrapper (children emitted directly)
//     for every other variant, both carrying the `--pb-grid-min` custom
//     property from props.min.
//
// Faithful to the v11 template:
//
//   - variant falls back to "auto" (`props.variant|default('auto')`) and only
//     the exact value "rankmods" selects the child-wrapping branch (an unknown
//     non-empty variant falls through to the auto branch, exactly like the
//     Twig `{% if variant == 'rankmods' %}` test);
//   - min falls back to "280px" (`props.min|default('280px')`) and is emitted
//     verbatim into the style attribute as `--pb-grid-min: <min>;` — the v11
//     template applies no width-shape regex here (unlike header_decor), so a
//     hostile value is neutralised by html/template's CSS-context escaping
//     rather than a hand-rolled allow-list;
//   - the wrapper is always rendered even when children is empty (the v11
//     template has no `{% if children %}` guard), and every child is rendered
//     in order through the injected block dispatcher with path
//     `pb_path + "/children/" + index` and the forwarded preview flag.
//
// Out of scope / not wired here (deferred to the integrator; the component only
// renders the resolved data it is handed):
//
//   - the page_builder/block.twig dispatch: rendering a child block is the
//     shared block dispatcher's job (a separate SSR concern); this package
//     accepts it as Config.Block and injects its escaped HTML verbatim,
//     mirroring the v11 `{% include "page_builder/block.twig" with {block:
//     child, pb_path: ..., pb_preview: ...} %}`;
//   - style.css / script.js: the component's peer assets are not embedded here
//     (they are static resources, never executed server-side);
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["grid"]); this package is the render/schema twin, it
//     touches no shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they run in a --network none
// container with GOPROXY=off.
package grid
