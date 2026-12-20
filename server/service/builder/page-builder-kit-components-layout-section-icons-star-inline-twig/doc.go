// Package starinline implements the Page Builder icon "star" (星形/热度 star
// glyph), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/layout/section/icons/star.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/star.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/star.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/layout/section/template.twig
//     (props.icon == 'fire' selects icon_name = 'star', icon_mod = 'hot'; the
//     section head is then rendered by shared/sec_head.twig, which includes
//     component_icon.twig with { component: 'section', name: 'star', mode:
//     'img' }. The .inline.twig fragment this package mirrors is the
//     inline-variant sibling that component_icon.twig would include in place
//     of the .svg when mode is 'inline'). A different component
//     (member/benefits_panel) owns a byte-identical star icon under its own
//     icons/ set with category "member"; that is a separate fragment, not this
//     one.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only five-point star glyph: a single <polygon> child whose
//     points attribute is byte-identical to v11
//     ("12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7
//     14.14 2 9.27 8.91 8.26 12 2");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package starinline
