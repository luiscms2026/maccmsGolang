// Package sorthitsweekinline implements the Page Builder icon
// "sort-hits-week" (周热度/周热度排序图标), the Go-native counterpart of the
// v11 inline icon file
// page-builder-kit/components/layout/section/icons/sort-hits-week.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/sort-hits-week.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/sort-hits-week.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/layout/section/template.twig
//     builds the sort_links entries (lines 56/61/67) with
//     { value: 'hits_week', label: '周热度', lang: 'string_sort_hits_week',
//     icon: 'sort-hits-week' } and icon_component: 'section' (line 84), then
//     page-builder-kit/shared/sec_head.twig renders each link's icon via
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: link.icon_component|default('section'), name: link.icon,
//     class: 'bili-sec__sort-ico', mode: 'inline' } %}; the mode="inline" body
//     of that glyph is exactly this fragment, the img mode renders the .svg
//     file via <img>). The same { value: 'hits_week', icon: 'sort-hits-week' }
//     entries also appear in page-builder-kit/shared/section_sort_links.twig
//     (lines 33/38/44).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "calendar" glyph (周热度/week heat): seven <path>
//     strokes plus one <rect> (the rounded calendar card body), each d
//     attribute byte-identical to v11 — the week variant marks the week days
//     with four horizontal tick strokes (M6 14h2 / M10 14h2 / M14 14h2 /
//     M18 14h0, the last a zero-length tick) instead of the month variant's
//     six day dots;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the sort <a> link, its label and direction indicator all
// live in the shared sec_head.twig + component_icon.twig wrappers (different
// pieces), not in this icon fragment. The component is not wired into any
// shared registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package sorthitsweekinline
