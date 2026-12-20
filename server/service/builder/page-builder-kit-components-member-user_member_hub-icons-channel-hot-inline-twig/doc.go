// Package channelhotinline implements the Page Builder icon "channel-hot"
// (热门/最近更新 频道图标 — lightning-bolt "hot" glyph), the Go-native
// counterpart of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/channel-hot.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/channel-hot.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/channel-hot.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     none in-tree. The owning page-builder-kit/components/member/
//     user_member_hub/template.twig does not include this icon (it uses vip/
//     coins/checkin/bell/benefits/profile/points/invite and member_hub_menu
//     chevron-right/icon-* entries); channel-hot is a sibling asset in the
//     user_member_hub icons/ set, selected by the wrapper only if a caller
//     passes { component: 'user_member_hub', name: 'channel-hot',
//     mode: 'inline' }. The identical lightning-bolt glyph is also shipped
//     byte-identically under chrome/channel_strip/icons/channel-hot.inline.twig,
//     which IS referenced by chrome/channel_strip/template.twig (line 46,
//     mode: 'img'); this package owns only the member/user_member_hub copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "hot/lightning bolt" glyph: a single <path> whose d
//     attribute is byte-identical to v11
//     ("M13 2L4.5 13.5H11L10 22l8.5-11.5H13L13 2z");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true" and drop focusable; for inline mode the
//     wrapper component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/user_member_hub block template is a separate
// component (a separate task). The component is not wired into any shared
// registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package channelhotinline
