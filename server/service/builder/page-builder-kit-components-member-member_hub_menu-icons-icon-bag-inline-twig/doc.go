// Package iconbaginline implements the Page Builder icon "icon-bag"
// (购物袋/shopping bag 金币商城 glyph), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-bag.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-bag.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-bag.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_hub_menu/template.twig
//     (the 9-entry 会员中心 H5 快捷入口 menu item
//     { key: 'mall', url: 'user/mall', icon: 'icon-bag', ico: 'bag',
//     label: '金币商城', lang: 'mall_title' } is rendered with
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_hub_menu', name: 'icon-bag',
//     class: 'member-hub-menu__svg', mode: 'inline' } %}).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "shopping bag" glyph: three <path> children whose d
//     attributes are byte-identical to v11 (bag body, then the top rim line,
//     then the handle arc);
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
// fragment. The owning member/member_hub_menu block template is a separate
// component (a separate task). The component is not wired into any shared
// registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package iconbaginline
