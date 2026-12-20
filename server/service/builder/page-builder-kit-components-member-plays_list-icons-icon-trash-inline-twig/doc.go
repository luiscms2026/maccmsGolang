// Package icontrashinline implements the Page Builder icon "icon-trash"
// (播放记录「清空/删除」垃圾桶图标), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/member/plays_list/icons/icon-trash.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/plays_list/icons/icon-trash.inline.twig
//   - img variant:  page-builder-kit/components/member/plays_list/icons/icon-trash.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/plays_list/template.twig
//     (two call sites, both mode 'inline': the 「清空全部播放记录」 clear-all
//     button at template.twig:22 with class 'member-history__clear-ico', and the
//     「删除这条记录」 per-row delete button at template.twig:158 with class
//     'plays-list__del-ico member-history__del-ico'). The same glyph is also
//     shipped byte-identically under member/favs_list/icons/icon-trash and
//     shared/svg/icon-trash (md5 a85f8c8f…), each as its own copy; this
//     package owns only the member/plays_list copy.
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
//   - a 24x24 stroke-only trash-can glyph: one <polyline> (the lid), one
//     <path> (the can body), and two <line> (the vertical handle strokes),
//     whose attribute data are byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants and the wrapper add aria-hidden="true"; for inline mode the
//     wrapper component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package icontrashinline
