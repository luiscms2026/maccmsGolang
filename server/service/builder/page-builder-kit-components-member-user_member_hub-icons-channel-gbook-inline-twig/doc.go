// Package channelgbookinline implements the Page Builder icon "channel-gbook"
// (留言/gbook 频道图标), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/channel-gbook.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/channel-gbook.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/channel-gbook.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning component: page-builder-kit/components/member/user_member_hub/component.json
//     (id "user_member_hub", category "member", kind "member")
//
// The same glyph is shipped byte-identically (md5 1804edc401f198188444a4c36e8fae7f)
// under three component dirs — chrome/channel_strip, layout/section and
// member/user_member_hub — each as its own component-dir copy. This package owns
// only the member/user_member_hub copy.
//
// Call sites in v11: unlike the layout/section and chrome/channel_strip copies
// (the former is selected by the section template's icon_name='channel-gbook' /
// icon_mod='art' branch, the latter by
// channel_strip/template.twig:101,184 via component_icon.twig with
// { component: 'channel_strip', name: 'channel-gbook', mode: 'inline' }), the
// member/user_member_hub copy is shipped but NOT referenced by
// user_member_hub/template.twig — that template only includes icons vip, coins,
// checkin, bell and chevron-right (via member_hub_menu). It is a v11-side
// shipped-but-unreferenced asset; the Go side mirrors it verbatim so the
// component inventory stays complete (组件不等于整站 — this package is one icon
// fragment, not the user_member_hub block or the whole site).
//
// Scope. This package owns exactly one icon fragment: the static inline SVG body
// rendered for mode "inline", plus the icon identity metadata (Component) and the
// props schema (Schema). An icon is a designer-inert asset — it has no
// component.json and no props — so the props schema is empty by construction and
// Render emits a fixed SVG fragment with no dynamic interpolation, hence no
// escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "message bubble with two text lines" glyph: two
//     <path> children whose d attributes are byte-identical to v11 (the bubble
//     outline with tail, then the two inner line strokes);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the user_member_hub hero/quick/menu markup
// (pb-member-hub*), its script.js/style.css, and the maccms.path_tpl asset URL
// base all live in the shared component_icon.twig wrapper and the
// user_member_hub template (different pieces), not in this icon fragment. The
// component is not wired into any shared registry, route, menu or the
// pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package channelgbookinline
