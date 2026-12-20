// Package iconbellinline implements the Page Builder icon "icon-bell"
// (消息铃铛/notification bell glyph), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-bell.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-bell.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-bell.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_hub_menu/template.twig
//     ({% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_hub_menu', name: 'icon-bell', class: 'member-hub-menu__svg',
//     mode: 'inline' } %}). The same 285-byte glyph is also shipped
//     byte-identically under chrome/notify_bell/icons/icon-bell.inline.twig,
//     shared/svg/icon-bell.inline.twig and the member/member_nav icon copy; this
//     package owns only the member_hub_menu copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "notification bell" glyph: two <path> children whose
//     d attributes are byte-identical to v11 (bell bowl, then clapper);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <a class="member-hub-menu__link">/badge/dropdown markup
// and the script.js-driven member hub behavior all live in the member_hub_menu
// template and the shared component_icon.twig wrapper (different pieces), not
// in this icon fragment. The component is not wired into any shared registry,
// route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package iconbellinline
