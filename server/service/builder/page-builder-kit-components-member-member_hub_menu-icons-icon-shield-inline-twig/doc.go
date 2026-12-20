// Package iconshieldinline implements the Page Builder icon "icon-shield"
// (盾牌勾选/shield-with-check glyph, the security/verification mark), the
// Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-shield.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-shield.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-shield.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - component:    page-builder-kit/components/member/member_hub_menu/component.json
//     ("id":"member_hub_menu","category":"member")
//
// The 389-byte shield-with-check glyph is also shipped byte-identically under
// member/member_nav/icons/icon-shield.inline.twig; this package owns only the
// member_hub_menu copy.
//
// Wiring status. Unlike icon-bell/icon-wallet/icon-receipt etc., icon-shield
// is currently a spare glyph in the icon library: it is NOT referenced by any
// member_hub_menu/template.twig menu item, nor by member_nav/template.twig.
// Its CSS modifier does exist — style.css:78 defines
// `.member-hub-menu__ico--shield { color: inherit; }` (and shared/member.css
// has `.member-tile__ico--shield`) — so the glyph is reserved for a future
// "安全/账号安全" entry, but no template includes it today. This package
// therefore renders the glyph faithfully without inventing a consumer.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "shield-with-check" glyph: two <path> children whose
//     d attributes are byte-identical to v11 (shield outline, then check mark);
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
package iconshieldinline
