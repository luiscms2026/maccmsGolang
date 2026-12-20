// Package iconsearchinline implements the Page Builder icon "icon-search"
// (搜索/search magnifier glyph), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/plays_list/icons/icon-search.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/plays_list/icons/icon-search.inline.twig
//   - img variant:  page-builder-kit/components/member/plays_list/icons/icon-search.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//
// Wiring status (v11, factual). The plays_list icon-search is shipped as an
// icon asset of the plays_list component (see
// page-builder-kit/components/member/plays_list/icons/) but is not referenced
// by plays_list/template.twig, which consumes only icon-trash / icon-play-line /
// icon-book / icon-history. The member-center search action that toggles the
// plays-list search box (data-plays-search-toggle /
// aria-controls="plays-list-search") lives in
// page-builder-kit/components/member/member_shell/template.twig:37 and
// member_shell_sheet/template.twig:37, each using its own copy
// (component: 'member_shell' / 'member_shell_sheet', name: 'icon-search',
// mode: 'inline'). This package owns only the member/plays_list copy, which is
// byte-identical to those two (all three inline bodies share md5
// f5ced264a9f6c87f1a3be1a624e466c9). 未接线 (unwired): in v11 the plays_list
// icon-search has no plays_list template consumer — wiring it, if ever needed,
// is an integrator decision outside this fragment.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props (the parent
// plays_list component.json props such as show_clear belong to the template
// component, not to the icon) — so the props schema is empty by construction
// and Render emits a fixed SVG fragment with no dynamic interpolation, hence
// no escaping surface.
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
// fragment. The owning member/plays_list block template (including the search
// action that is actually wired in member_shell/member_shell_sheet) is a
// separate component (a separate task). The component is not wired into any
// shared registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package iconsearchinline
