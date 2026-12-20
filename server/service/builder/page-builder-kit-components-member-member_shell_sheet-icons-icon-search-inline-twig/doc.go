// Package iconsearchinline implements the Page Builder icon "icon-search"
// (搜索/search magnifier glyph), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/member/member_shell_sheet/icons/icon-search.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_shell_sheet/icons/icon-search.inline.twig
//   - img variant:  page-builder-kit/components/member/member_shell_sheet/icons/icon-search.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_shell_sheet/template.twig
//     (the 会员中心壳层(PB + 主题复用) header; when props.mnav_action == 'search'
//     the member-nav action button that toggles the plays-list search box is
//     rendered with
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_shell_sheet', name: 'icon-search',
//     class: 'member-mnav__action-ico', mode: 'inline' } %}).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "magnifying glass / search" glyph rendered as one
//     <circle> lens plus one <path> handle, both stroke="currentColor" with
//     stroke-width="1.8" (no root-level stroke attributes — they are per
//     element here, unlike the member_hub_menu icons);
//   - the <circle> attributes cx/cy/r and the <path> d attribute are
//     byte-identical to v11 (cx=10.8 cy=10.8 r=6.2; d="m16 16 4 4" with
//     stroke-linecap="round");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/member_shell_sheet block template (including the
// mnav_action 'search' button that consumes this icon) is a separate component
// (a separate task). The component is not wired into any shared registry,
// route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package iconsearchinline
