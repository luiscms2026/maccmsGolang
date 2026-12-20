// Package pointsinline implements the Page Builder icon "points" (金币记录/
// 积分 glyph), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/points.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/points.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/points.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/member/user_member_hub/component.json
//     (id user_member_hub, category member, kind member; props is empty for the
//     block, and the icon itself has no component.json).
//   - consumer:     user_member_hub/template.twig builds the "更多服务" quick-menu
//     tiles; the tile `{url: 'user/plog', icon: 'points', label: '金币记录',
//     lang: 'user_jfjl'}` is rendered through the shared wrapper as
//     `{ component: 'user_member_hub', name: 'points', mode: 'inline' }`.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "stack of two receipts/pages" glyph: two <path>
//     children whose d attributes are byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none" — the stroke is NOT set on the root:
//     each path carries its own stroke="currentColor" stroke-width="3", the
//     first path also stroke-linejoin="round" (no stroke-linecap) and the
//     second also stroke-linecap="round" (no stroke-linejoin), exactly as v11;
//   - the inline variant carries focusable="false" (the .svg img/current
//     variants omit it); the inline fragment adds no aria-hidden attribute (the
//     component_icon.twig wrapper owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package pointsinline
