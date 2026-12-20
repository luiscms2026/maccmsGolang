// Package starinline implements the Page Builder icon "star" (星形/star
// glyph), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/benefits_panel/icons/star.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/benefits_panel/icons/star.inline.twig
//   - img variant:  page-builder-kit/components/member/benefits_panel/icons/star.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/benefits_panel/template.twig
//     (lines 17 and 51: {% include
//     "page-builder-components/_shared/component_icon.twig" with
//     { component: 'benefits_panel', name: 'star',
//     class: 'pb-benefits__badge-svg' / 'pb-benefits__cta-svg',
//     mode: 'inline' } %}). The identical 301-byte glyph is also shipped
//     byte-identically under layout/section/icons/star.inline.twig (the
//     section component's rating star copy); this package owns only the
//     member/benefits_panel copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "star" glyph: one <polygon> child whose points
//     attribute is byte-identical to v11 (the 11-vertex five-pointed star
//     outline);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true" and drop focusable; for inline mode the
//     wrapper component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/benefits_panel block template, its hero/stats/
// actions markup and script.js-driven behavior are separate components
// (separate tasks). The component is not wired into any shared registry, route,
// menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package starinline
