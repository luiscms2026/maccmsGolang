// Package iconshieldinline implements the Page Builder icon "icon-shield"
// (安全/隐私盾牌 glyph, a shield outline with an inner check mark), the
// Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/member_nav/icons/icon-shield.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_nav/icons/icon-shield.inline.twig
//   - img variant:  page-builder-kit/components/member/member_nav/icons/icon-shield.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     none. Unlike the sibling member_nav icons (icon-home,
//     icon-id-card, icon-bell, icon-users, icon-fav, icon-history, icon-wallet,
//     icon-receipt, each referenced by member_nav/template.twig), no
//     page-builder-kit .twig or .js references icon-shield: it is an orphan
//     icon asset. The only trace is anticipatory styling in
//     page-builder-kit/components/member/member_hub_menu/style.css:78
//     (.member-hub-menu__ico--shield) and
//     page-builder-kit/shared/css/member.css:1131 /
//     shared/css/member-mobile.css:333 (.member-tile__ico--shield), none of
//     which is reached by any current template. The same 389-byte inline glyph
//     is shipped byte-identically under
//     components/member/member_hub_menu/icons/icon-shield.inline.twig; this
//     package owns only the member_nav copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "shield + check" glyph: two <path> children whose d
//     attributes are byte-identical to v11 (shield outline, then check mark);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the member-nav <ul>/<li>/<a> list and label markup, and the
// script.js-driven behavior all live in the member_nav template and the shared
// component_icon.twig wrapper (different pieces), not in this icon fragment.
// Because v11 has no consumer for icon-shield, wiring it into any nav entry is
// an integrator decision outside this slice. The component is not wired into
// any shared registry, route, menu or the pagebuilder sanitizer, and performs
// no network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package iconshieldinline
