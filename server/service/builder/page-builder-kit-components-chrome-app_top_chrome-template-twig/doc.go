// Package apptopchrome is the Go-native port of the v11 PageBuilder kit
// component page-builder-kit/components/chrome/app_top_chrome/template.twig
// (the np2 preset's site-header chrome: logo, channel nav, chip strip, search
// entry and the member/user dropdown). It owns the typed props schema
// (component.json), the resolved render model, the embedded html/template and
// the render entrypoint, mirroring confirmed.md B04 ("受限 Go 模板、组件 JSON
// 和样式") — Go html/template replaces the Twig template, not Twig itself.
//
// Scope of this slice:
//   - the component.json props schema (tab/embed_search/logo) with defaults;
//   - the pure resolution helpers (logo chain, brand derivation, active-tab and
//     chip-home defaults) that turn props + resolved context into the model;
//   - the embedded html/template that renders the <header> fragment and the
//     Render entrypoint.
//
// 组件不等于整站: this package renders only the header fragment, never a full
// page document. The mac_url*/mac_module_label/mac_top_types/mac_type/
// mac_get_user_portrait resolutions, the style.css/script.js assets and the
// shared user_avatar.twig / component_icon.twig partials are the integrator's
// (or their own component slices') concern: this package accepts already-
// resolved URLs, labels and the avatar src and renders them contextually
// escaped. It touches no public registry, route, menu or migration and adds no
// dependency. All helpers are pure and in-memory, so the package builds and
// tests in a --network none container with GOPROXY=off.
package apptopchrome
