// Package iconwalletinline implements the Page Builder icon "icon-wallet"
// (钱包/充值中心/wallet glyph), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/member_nav/icons/icon-wallet.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_nav/icons/icon-wallet.inline.twig
//   - img variant:  page-builder-kit/components/member/member_nav/icons/icon-wallet.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_nav/template.twig
//     ({% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_nav', name: 'icon-wallet', class: 'member-nav__svg',
//     mode: 'inline' } %}, inside
//     <span class="member-nav__ico member-nav__ico--wallet" aria-hidden="true">
//     for the 充值中心/Recharge entry). The same 349-byte glyph is also shipped
//     byte-identically under components/member/member_hub_menu/icons/icon-wallet.inline.twig;
//     this package owns only the member_nav copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "wallet" glyph: two <path> children whose d
//     attributes are byte-identical to v11 (wallet body/card, then clasp);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <a class="member-nav__link member-nav__link--vip">
// anchor and the <span class="member-nav__ico member-nav__ico--wallet"> shell
// all live in the member_nav template and the shared component_icon.twig
// wrapper (different pieces), not in this icon fragment. The component is not
// wired into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package iconwalletinline
