// Package iconwalletinline implements the Page Builder icon "icon-wallet"
// (会员中心「充值中心」/recharge wallet glyph), the Go-native counterpart of the
// v11 inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-wallet.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-wallet.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-wallet.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_hub_menu/template.twig
//     (line 7: the {key:'upgrade', icon:'icon-wallet', ico:'wallet',
//     label:'充值中心', url:'user/buy'} menu entry is rendered via
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_hub_menu', name: 'icon-wallet', class:
//     'member-hub-menu__svg', mode: 'inline' } %} — the 会员中心移动端菜单
//     「充值中心」/user/buy entry). Unlike several sibling icons that are
//     shipped but unreferenced, icon-wallet IS consumed by
//     member_hub_menu/template.twig. The same glyph is also shipped
//     byte-identically under member/member_nav/icons/icon-wallet.inline.twig
//     (md5 beef76fc8c45668840e3270677237cbe, consumed by
//     member_nav/template.twig:43); this package owns only the member_hub_menu
//     copy — the member_nav copy is a separate fragment/component.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "wallet" glyph (a card/coin holder with a clasp): two
//     <path> children whose d attributes are byte-identical to v11 (the wallet
//     body/card silhouette and the clasp line);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the member_hub_menu <nav>/<ul>/<li> menu markup and its
// script.js/style.css, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper and the member_hub_menu/member_nav
// templates (different pieces), not in this icon fragment. The component is not
// wired into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package iconwalletinline
