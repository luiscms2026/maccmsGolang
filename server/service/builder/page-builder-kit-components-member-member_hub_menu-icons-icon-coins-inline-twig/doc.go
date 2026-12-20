// Package iconcoinsinline implements the Page Builder icon "icon-coins"
// (金币/coins glyph), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-coins.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-coins.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-coins.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     none in the current v11 tree. The member_hub_menu template
//     (page-builder-kit/components/member/member_hub_menu/template.twig) includes
//     icon-wallet/icon-receipt/icon-bag/icon-calendar/icon-bell/icon-fav/
//     icon-history/icon-id-card/icon-user-plus/chevron-right, but no
//     `name: 'icon-coins'` include; the user_member_hub template
//     (page-builder-kit/components/member/user_member_hub/template.twig) uses a
//     DIFFERENT 48x48 glyph at user_member_hub/icons/coins.inline.twig (name
//     'coins', component 'user_member_hub'), not this 24x24 one. So this
//     fragment is an orphaned member_hub_menu icon in v11 — prepared but not
//     wired into any template. It is implemented here as its own fragment so a
//     future `{ component: 'member_hub_menu', name: 'icon-coins', mode:
//     'inline' }` include resolves to the byte-identical glyph.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "coins" glyph: one <circle> plus three <path>
//     children whose attributes are byte-identical to v11 (the back coin
//     circle, its rim arc, the "$"-style stroke, and the two front-coin
//     chevrons);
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
package iconcoinsinline
