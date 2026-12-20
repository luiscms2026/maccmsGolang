// Package iconuserplusinline implements the Page Builder icon "icon-user-plus"
// (会员中心「邀请好友」/invite "user plus" glyph), the Go-native counterpart
// of the v11 inline icon file
// page-builder-kit/components/member/member_hub_menu/icons/icon-user-plus.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_hub_menu/icons/icon-user-plus.inline.twig
//   - img variant:  page-builder-kit/components/member/member_hub_menu/icons/icon-user-plus.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_hub_menu/template.twig
//     (line 15: menu item {key: 'invite', ... icon: 'icon-user-plus',
//     ico: 'invite', label: '邀请好友', lang: 'string_user_invite'}; rendered by
//     line 21's generic {% include "page-builder-components/_shared/
//     component_icon.twig" with { component: 'member_hub_menu', name: it.icon,
//     class: 'member-hub-menu__svg', mode: 'inline' } %}). Unlike some other
//     shipped icons in this component's set (e.g. icon-users), icon-user-plus is
//     actually referenced by member_hub_menu/template.twig — it is the 会员中心
//     mobile H5 menu 「邀请好友」 (user/invite) entry.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "user plus" glyph (a person plus a plus sign): one
//     <path> child (the person's body), one <circle> child (the head) and two
//     <line> children (the plus cross), whose attributes are byte-identical to
//     v11;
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
// shared component_icon.twig wrapper and the member_hub_menu template
// (different pieces), not in this icon fragment. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package iconuserplusinline
