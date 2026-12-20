// Package iconreceiptinline implements the Page Builder icon "icon-receipt"
// (充值记录/order-receipt glyph), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-receipt.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-receipt.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-receipt.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_hub_menu/template.twig
//     ({% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_hub_menu', name: 'icon-receipt',
//     class: 'member-hub-menu__svg', mode: 'inline' } %} for the
//     {key:'orders', url:'user/orders', ico:'receipt', label:'充值记录'}
//     menu entry). The same 314-byte glyph is also shipped byte-identically
//     under member/member_nav/icons/icon-receipt.inline.twig; this package
//     owns only the member_hub_menu copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "receipt" glyph: three <path> children whose d
//     attributes are byte-identical to v11 (receipt body with zigzag left/right
//     edges, then two horizontal rule lines);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <a>/<span> menu-item markup and the script.js-driven
// [data-mac-member-hub-menu] behavior, and the maccms.path_tpl asset URL base
// all live in the member_hub_menu template and the shared component_icon.twig
// wrapper (different pieces), not in this icon fragment. The component is not
// wired into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package iconreceiptinline
