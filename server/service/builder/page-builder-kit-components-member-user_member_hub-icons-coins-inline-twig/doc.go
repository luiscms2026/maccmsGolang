// Package coinsinline implements the Page Builder icon "coins"
// (金币/coins 双币图形), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/coins.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/coins.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/coins.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     (line 44, the hero stats entry — `{ component: 'user_member_hub', name:
//     'coins', class: 'pb-member-hub__stat-svg', mode: 'inline' }` rendered
//     next to user.user_points; and line 105, the "更多服务" tiles entry
//     {url: 'user/mall', icon: 'coins', label: '金币商城', lang: 'mall_title'},
//     rendered on line 115 through
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: tile.pack|default('user_member_hub'), name: tile.icon,
//     class: 'pb-member-hub__menu-svg', mode: 'inline' } %} — coins has no
//     `pack`, so the owning component resolves to 'user_member_hub').
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "coins" glyph: one <circle> (the back coin) plus
//     three <path> children whose d attributes are byte-identical to v11 (the
//     back-coin rim arc, the "$"-style stroke, and the two front-coin
//     chevrons);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none" (no root-level stroke attributes — the
//     stroke="currentColor", stroke-width="3", stroke-linecap="round" and
//     stroke-linejoin="round" live on each child element);
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/user_member_hub block template, its hero/stats/
// quick-nav/menu markup and script.js-driven behavior are separate components
// (separate tasks). The component is not wired into any shared registry, route,
// menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package coinsinline
