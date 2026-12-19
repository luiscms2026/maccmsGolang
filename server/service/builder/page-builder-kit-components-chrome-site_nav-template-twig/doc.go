// Package sitenav implements the Page Builder kit component "site_nav" (v11
// page-builder-kit/components/chrome/site_nav) as a Go-native deliverable: the
// typed props schema mirrored from component.json, the resolve logic of
// template.twig and a render entrypoint that delegates the header markup to the
// shared site_header_bar fragment (a separate F task).
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/styleMode/
//     peer_styles/assets) and the props schema (max/show_search/logo) with the
//     component.json defaults and the [1,20] max bound;
//
//   - the typed Props (max/show_search/logo plus the runtime-injected
//     type_ids, which template.twig reads but component.json does not declare)
//     and NormalizeProps, which applies the v11 `|default` chain without
//     mutating the input;
//
//   - ResolveLogo / ResolveTypeIDs / Resolve, which mirror template.twig's
//     `{% set %}` chain exactly:
//
//     _logo      = (props.logo|trim) ?: (mac_theme_design().logo|trim)
//     ?: (maccms.site_logo|trim)
//     _type_ids  = props.type_ids; if empty -> mac_theme_design().navbar.type_ids
//     include site_header_bar with {type_ids, max: props.max|default(8),
//     show_search: props.show_search|default(true),
//     logo: _logo}
//
//     and Resolved, the typed "with" clause that is the component's only
//     render output;
//
//   - Render, which resolves and delegates to an injected HeaderBarRenderer
//     seam (the site_header_bar fragment).
//
// Out of scope / not wired here (deferred to the integrator; the component only
// resolves and delegates the data it is handed):
//
//   - the actual `<header class="hd …">` markup: v11 template.twig
//     `{% include "page-builder-components/_shared/site_header_bar.twig" with
//     … %}` is the shared fragment's own slice
//     (page-builder-kit/shared/site_header_bar.twig, a separate F task — F01019);
//     this package accepts a HeaderBarRenderer and calls it with the resolved
//     "with" params, mirroring Twig's include semantics;
//   - the sub-partials inside site_header_bar (brand_logo / type_nav_cards /
//     user_avatar / icon) and the notify_bell component: those are their own
//     component slices; site_nav never renders them itself;
//   - style.css / script.js / the three icon-*.svg: the component's peer
//     assets are not embedded here (they are static resources, never executed
//     server-side);
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["site_nav"]); this package is the render/schema twin, it
//     touches no shared registry, menu, route or migration.
//
// The schema and resolver are pure in-memory (deterministic, no
// network/filesystem/database/cache access), so they run in a --network none
// container with GOPROXY=off.
package sitenav
