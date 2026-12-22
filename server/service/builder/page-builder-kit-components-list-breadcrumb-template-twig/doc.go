// Package breadcrumb implements the Page Builder component "breadcrumb" (面包屑
// 导航), the Go-native counterpart of the v11 component
// page-builder-kit/components/list/breadcrumb/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/list/breadcrumb/template.twig
//   - props schema: page-builder-kit/components/list/breadcrumb/component.json
//   - fixture:      page-builder-kit/components/list/breadcrumb/fixtures/default.json
//   - styles:       page-builder-kit/components/list/breadcrumb/style.css
//   - script:       page-builder-kit/components/list/breadcrumb/script.js (no-op)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (auto/sep, plus the runtime-injected items), the component.json-
// equivalent metadata and the render entrypoint reproducing the v11 markup: a
// <nav class="pb-breadcrumb mac-crumb" aria-label="breadcrumb"> with one item
// per entry, separated by the sep token.
//
// Faithful to the v11 template:
//   - sep defaults to "›" (component.json default);
//   - auto defaults to false via `p.auto|default(false)` — when true and items
//     is empty, the items are auto-derived from the context: [首页 (maccms.path)]
//     plus the first non-empty of obj.type_name → obj.vod_name → param.wd (the
//     last with the 搜索： name prefix);
//   - an item with a non-empty url renders as <a href data-lang>, otherwise a
//     <span>; the name_prefix (with its own data-lang) precedes the name;
//   - the separator <span class="pb-breadcrumb__sep"> is emitted between items
//     (not after the last).
//
// Out of scope (integrator / shared infrastructure). The runtime items and the
// context values (maccms.path, obj.type_name / obj.vod_name, param.wd) are SSR
// concerns: Render receives them through Config. The component is not wired
// into any shared registry, route, menu or migration (its id and props schema
// already live in pagebuilder/kitdata.go and scaffold_defaults.go), and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package breadcrumb
