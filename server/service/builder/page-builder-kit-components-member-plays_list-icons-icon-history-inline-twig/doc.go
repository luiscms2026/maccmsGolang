// Package iconhistoryinline implements the Page Builder icon "icon-history"
// (播放记录/play-history clock-rotate glyph), the Go-native counterpart of the
// v11 inline icon file
// page-builder-kit/components/member/plays_list/icons/icon-history.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/plays_list/icons/icon-history.inline.twig
//   - img variant:  page-builder-kit/components/member/plays_list/icons/icon-history.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/member/plays_list/component.json
//     (id plays_list, category member, kind member; the only prop show_clear
//     belongs to the template component, not to this icon).
//   - consumer:     page-builder-kit/components/member/plays_list/template.twig
//     empty state (the "暂无播放记录/plays_empty_hint" empty list item):
//     {% include "page-builder-components/_shared/component_icon.twig" with {
//     component: 'plays_list', name: 'icon-history',
//     class: 'plays-list__empty-ico', mode: 'inline' } %}, rendered inside
//     <div class="plays-list__empty-art" aria-hidden="true">.
//     The same glyph is also shipped byte-identically under shared/svg,
//     member/member_nav and member/member_hub_menu icon copies; this package
//     owns only the member/plays_list copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "history / clock-rotate" glyph: three <path> children
//     whose d attributes are byte-identical to v11 (clock circle with reset
//     arrow, then the upper-left reset arm, then the clock hands);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>, and in this consumer
//     the empty-art <div> itself carries aria-hidden="true").
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the plays-list__empty-ico class, the empty-state
// <li class="plays-list__empty"> shell and its title/hint/cta text, and the
// maccms.path_tpl asset URL base all live in the plays_list template and the
// shared component_icon.twig wrapper (different pieces), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package iconhistoryinline
