// Package sorthitsinline implements the Page Builder icon "sort-hits"
// (总热度/Total hits 排序图标), the Go-native counterpart of the v11 inline
// icon file page-builder-kit/components/layout/section/icons/sort-hits.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/sort-hits.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/sort-hits.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/shared/section_sort_links.twig (lines 40,
//     46: the sort option { value: 'hits', label: '总热度', lang:
//     'string_sort_hits', icon: 'sort-hits' }, with line 61 icon_component:
//     'section') and page-builder-kit/components/layout/section/template.twig
//     (lines 63, 69, 84: the section component inlines the same sort_defs for
//     head_sort in vod_show/content_show). Both feed sec_head.twig, whose
//     sort-link loop (sec_head.twig:27-32) includes component_icon.twig with
//     { component: 'section', name: 'sort-hits', mode: 'inline' }.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "lightning bolt / zap" glyph (the 总热度 sort icon):
//     a single <path> whose d attribute is byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Disambiguation. The same lightning-bolt glyph is also shipped byte-identically
// under chrome/channel_strip/icons/channel-hot and
// member/user_member_hub/icons/channel-hot, each as its own component-dir copy
// with a different icon name; this package owns only the layout/section
// "sort-hits" copy.
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package sorthitsinline
