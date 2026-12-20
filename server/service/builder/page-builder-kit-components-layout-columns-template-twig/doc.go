// Package columns implements the Page Builder component "columns" (多列布局),
// the Go-native counterpart of the v11 component
// page-builder-kit/components/layout/columns/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/layout/columns/template.twig
//   - props schema: page-builder-kit/components/layout/columns/component.json
//   - styles:       page-builder-kit/components/layout/columns/style.css
//   - script:       page-builder-kit/components/layout/columns/script.js
//   - fixture:      page-builder-kit/components/layout/columns/fixtures/default.json
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: the <div class="bili-columns"> grid
// wrapper whose --pb-cols / --pb-stack-at custom properties are derived from the
// column fractions, with one <div class="bili-columns__col"> per column whose
// children are the already-rendered slot blocks.
//
// Faithful to the v11 template:
//   - cols = props.cols (the runtime compat prop, data.persist.runtimeProps)
//     when non-empty, else [props.col_left|default(8), props.col_right|default(4)];
//     each value is emitted as "<n>fr" and joined into --pb-cols
//     (template.twig lines 1-7);
//   - stack_at = props.stack_at|default(720), emitted as --pb-stack-at (line 7);
//   - for each column index i in 0..len(cols)-1 the children are the positional
//     slot i (v11 slots[i] / slots["i"]); in preview mode (pb_preview) every
//     column is emitted even when empty, in production only columns whose
//     rendered children trim non-empty are emitted (lines 8-28);
//   - each child block is rendered through the injected Block renderer (the
//     page_builder/block.twig include), with pb_path = pb_path/i/j.
//
// Out of scope (integrator / other component tasks). The child block rendering
// behind page_builder/block.twig is an SSR/theme-layer concern, so Render
// receives it as a BlockRenderer and emits the result verbatim (already-escaped
// HTML, like Twig's safe-Markup capture). The style.css/script.js static assets
// are catalogued in the component.json metadata but not bundled here. The props
// sanitizer already lives in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["columns"]); this package does not touch it or any shared
// registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package columns
