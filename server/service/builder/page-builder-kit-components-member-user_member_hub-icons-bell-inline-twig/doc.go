// Package bellinline implements the Page Builder icon "bell" (消息铃铛/
// notification bell glyph), the Go-native counterpart of the v11 inline icon
// file page-builder-kit/components/member/user_member_hub/icons/bell.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/bell.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/bell.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     (line 85, the quick-entry item
//     {url: 'user/notify', icon: 'bell', pack: 'user_member_hub',
//     label: '消息中心', lang: 'notify_title'}, rendered as
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'user_member_hub', name: 'bell',
//     class: 'pb-member-hub__quick-svg', mode: 'inline' } %}). The template
//     comment notes this glyph is stroke=currentColor and therefore must be
//     rendered inline so it inherits --c-accent (img mode would resolve
//     currentColor to black).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "notification bell" glyph: two <path> children whose
//     d attributes are byte-identical to v11 (bell bowl, then clapper);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none";
//   - stroke/stroke-width/stroke-linecap/stroke-linejoin live on each <path>
//     (stroke="currentColor", stroke-width="3"; the bowl path carries
//     stroke-linejoin="round" and the clapper path carries
//     stroke-linecap="round"), NOT on the root — this distinguishes the
//     user_member_hub bell from the smaller 24x24 member_hub_menu
//     "icon-bell" glyph (viewBox 24x24, stroke-width 2, root-level linecap/
//     linejoin), which is a different component's different icon;
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true" and drop focusable; for inline mode the
//     wrapper component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/user_member_hub block template, its hero/stats/
// quick-nav/menu markup and script.js-driven behavior are separate components
// (separate tasks). The component is not wired into any shared registry, route,
// menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package bellinline
