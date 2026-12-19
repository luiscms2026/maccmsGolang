// Package headerdecor implements the Page Builder kit component "header_decor"
// (v11 page-builder-kit/components/chrome/header_decor) as a Go-native,
// self-contained deliverable: the typed props schema mirrored from
// component.json and an html/template renderer for template.twig's markup,
// plus positive/negative example tests.
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/peer_styles/
//     assets) and the props schema (width/height/image/show_banner1) with the
//     component.json defaults, the height range and the width shape check;
//   - NormalizeProps, which applies the v11 `|default(...)|trim` chain without
//     mutating the input, and Resolve, which turns props + the banner1 slot
//     HTML into the render model (safe width, clamped height, resolved image
//     URL), mirroring the template.twig `{% set %}` chain;
//   - Render, which executes a restricted Go html/template producing the
//     `<div class="pb-header-decor …">` fragment (the full-width / bounded
//     width strip, the optional background image, the optional banner1 host
//     slot and the height-0 empty output), using html/template's
//     context-aware escaping for every dynamic value.
//
// Out of scope / not wired here (deferred to the integrator; the component only
// renders the resolved data it is handed):
//
//   - the banner1 ad slot render: v11 template.twig `{% include
//     "page-builder-components/theme_ads/template.twig" with
//     {props:{slot:'banner1'}} %}` is the theme_ads component's own slice
//     (a separate F task); this package accepts the already-rendered, escaped
//     HTML as Data.Banner1HTML and emits it verbatim, mirroring Twig's
//     safe-Markup capture semantics;
//   - mac_url_img: image-URL normalisation is a shared helper; Resolve takes an
//     imgURL function and returns non-prefixed values unchanged when it is nil;
//   - style.css / script.js: the component's peer assets are not embedded here
//     (they are static resources, never executed server-side);
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["header_decor"]); this package is the render/schema
//     twin, it touches no shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they run in a --network none
// container with GOPROXY=off.
package headerdecor
