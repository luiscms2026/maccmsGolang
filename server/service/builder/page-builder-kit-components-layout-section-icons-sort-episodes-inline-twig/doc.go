// Package sortepisodesinline implements the Page Builder icon "sort-episodes"
// (集数排序 icon, the episode-count sort glyph), the Go-native counterpart of
// the v11 inline icon file
// page-builder-kit/components/layout/section/icons/sort-episodes.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/sort-episodes.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/sort-episodes.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/layout/section/template.twig
//     (line 52: the episodes sort option is emitted with icon: 'sort-episodes'
//     and icon_component defaults to 'section'); page-builder-kit/shared/sec_head.twig
//     (lines 28–32) then includes component_icon.twig with
//     { component: link.icon_component|default('section'), name: link.icon,
//     class: 'bili-sec__sort-ico', mode: 'inline' }. The .inline.twig fragment
//     this package mirrors is the inline-variant sibling that component_icon.twig
//     would include in place of the .svg when mode is 'inline'. The sort-episodes
//     glyph is only emitted when the section's head_sort is enabled and the
//     current content type's length-sort field is "episodes" (集数).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "episodes" glyph: one <rect> child (the outer frame,
//     x=3 y=4 width=18 height=16 rx=2) and one <path> child whose combined d
//     attribute (six subpaths) draws the three vertical dividers and three
//     horizontal rungs that read as stacked episodes, all byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <a class="bili-sec__sort-link"> sort link, the
// "集数排序" label and the maccms.path_tpl asset URL base all live in the
// section template, sec_head.twig and the shared component_icon.twig wrapper
// (different pieces), not in this icon fragment. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package sortepisodesinline
