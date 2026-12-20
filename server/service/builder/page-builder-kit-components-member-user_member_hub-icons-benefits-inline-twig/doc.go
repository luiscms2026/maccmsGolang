// Package benefitsinline implements the Page Builder icon "benefits"
// (我的权益/benefits 书签票券图标), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/member/user_member_hub/icons/benefits.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/benefits.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/benefits.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     (line 103, the "更多服务" tiles entry
//     {url: 'user/benefits', icon: 'benefits', label: '我的权益',
//     lang: 'user_my_benefits'}; line 115 renders it through
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: tile.pack|default('user_member_hub'), name: tile.icon,
//     class: 'pb-member-hub__menu-svg', mode: 'inline' } %} — benefits has no
//     `pack`, so the owning component resolves to 'user_member_hub').
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "benefits" glyph: a single <path> whose d attribute
//     is byte-identical to v11 ("M13 7.5h22a3 3 0 0 1 3 3v30L24 33l-14 7.5v-30a3 3 0 0 1 3-3Z");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none" (no root-level stroke attributes — the
//     stroke, stroke-width="3" and stroke-linejoin="round" live on the <path>);
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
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
package benefitsinline
