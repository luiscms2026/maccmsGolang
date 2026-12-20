// Package iconhistoryinline implements the Page Builder icon "icon-history"
// (播放记录/播放历史 icon), the Go-native counterpart of the v11 inline icon
// file page-builder-kit/components/member/member_hub_menu/icons/icon-history.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-history.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-history.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_hub_menu/template.twig
//     (line 13: the "plays" hub item sets icon = 'icon-history'; line 21
//     includes the shared component_icon.twig with { component:
//     'member_hub_menu', name: it.icon, class: 'member-hub-menu__svg',
//     mode: 'inline' }, which renders this .inline.twig fragment in place of
//     the .svg). The identical glyph is also shipped byte-identically under
//     member/member_nav, member/plays_list and shared/svg, each as its own
//     component-dir copy; this package owns only the member/member_hub_menu
//     copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "history" glyph (a clock face with a
//     counter-clockwise reset arrow): three <path> children whose d attributes
//     are byte-identical to v11 (the clock circle interrupted by the reset
//     arc, the reset arrow head at the top-left, and the two clock hands);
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
package iconhistoryinline
