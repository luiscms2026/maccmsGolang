// Package iconusersinline implements the Page Builder icon "icon-users"
// (会员中心「我的圈子」/social-circle "users" glyph), the Go-native counterpart
// of the v11 inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-users.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-users.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-users.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_nav/template.twig
//     (line 25: {% include "page-builder-components/_shared/component_icon.twig"
//     with { component: 'member_nav', name: 'icon-users', class:
//     'member-nav__svg', mode: 'inline' } %} — the 会员中心侧栏「我的圈子」
//     (user/dynamics) entry). The same glyph is shipped byte-identically under
//     both member/member_hub_menu/icons/ and member/member_nav/icons/; this
//     package owns only the member_hub_menu copy. Note that
//     member_hub_menu/template.twig does not itself include icon-users — its
//     menu items use icon-wallet/receipt/bag/calendar/bell/fav/history/id-card/
//     user-plus and chevron-right — so this is a shipped-but-unreferenced icon
//     in that component's icon set (the actual consumer is member_nav, a
//     different component).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "users" glyph (two people): three <path> children and
//     one <circle> child whose attributes are byte-identical to v11 (left
//     person's body, left head circle, right person's body, right head arc);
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
package iconusersinline
