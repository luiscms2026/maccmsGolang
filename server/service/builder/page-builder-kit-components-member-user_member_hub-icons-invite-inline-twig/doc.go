// Package inviteinline implements the Page Builder icon "invite"
// (会员中心「邀请好友」/invite "message bubble with three dots" glyph), the
// Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/invite.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/invite.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/invite.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     (the 更多服务 tiles array entry
//     {url: 'user/invite', icon: 'invite', label: '邀请好友',
//     lang: 'string_user_invite'}, rendered by the generic
//     {% include ".../_shared/component_icon.twig" with { component:
//     tile.pack|default('user_member_hub'), name: tile.icon, class:
//     'pb-member-hub__menu-svg', mode: 'inline' } %}; no `pack` is set on that
//     tile, so it defaults to the owning component user_member_hub).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "message bubble with three dots" glyph: one <path>
//     child (the rounded speech-bubble outline, with a tail), and a second
//     <path> child (three horizontal dot strokes drawn with h.01 sub-paths),
//     whose attributes are byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none";
//   - both paths carry their own stroke="currentColor" (the root carries no
//     stroke attribute): the outline uses stroke-width="3" stroke-linejoin="round"
//     and the dots use stroke-width="4" stroke-linecap="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the user_member_hub hero/quick/menu markup and its
// script.js/style.css, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper and the user_member_hub template
// (different pieces), not in this icon fragment. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package inviteinline
