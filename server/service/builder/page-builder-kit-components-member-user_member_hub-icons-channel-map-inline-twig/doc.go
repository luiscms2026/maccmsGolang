// Package channelmapinline implements the Page Builder icon "channel-map"
// (会员中心/站点地图 "folded map" glyph), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/user_member_hub/icons/channel-map.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/channel-map.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/channel-map.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     none in the current v11 tree. The user_member_hub template
//     (page-builder-kit/components/member/user_member_hub/template.twig) includes
//     vip/coins/checkin/bell/benefits/profile/points/invite (component
//     'user_member_hub') and icon-history/icon-fav/icon-receipt/chevron-right
//     (component 'member_hub_menu'), but no `{ component: 'user_member_hub',
//     name: 'channel-map' }` include. The channel-map glyph is actually wired
//     only from chrome/channel_strip (mode inline, template.twig:107,190) and
//     detail/website_detail (mode img, template.twig:44), each via its own
//     component-dir copy. So this fragment is an orphaned user_member_hub icon
//     in v11 — prepared but not wired into any template. It is implemented here
//     as its own fragment so a future `{ component: 'user_member_hub', name:
//     'channel-map', mode: 'inline' }` include resolves to the byte-identical
//     glyph.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "folded map" glyph: two <path> children whose d
//     attributes are byte-identical to v11 (the map outline plus its fold
//     lines);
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
package channelmapinline
