// Package listinline implements the Page Builder icon "list" (直播列表/list
// glyph), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/play/live_player/icons/list.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/play/live_player/icons/list.inline.twig
//   - img variant:  page-builder-kit/components/play/live_player/icons/list.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/play/live_player/template.twig
//     (line 133: {% include "page-builder-components/_shared/component_icon.twig"
//     with { component: 'live_player', name: 'list', class:
//     'live-player__bar-ico', mode: 'inline' } %}; the .inline.twig fragment this
//     package mirrors is the inline-variant sibling that component_icon.twig
//     would include in place of the .svg when mode is 'inline'). The same
//     component (play/live_player) also owns sibling icons grid/refresh/
//     channel-live under its own icons/ set; those are separate fragments, not
//     this one.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "list" glyph: three horizontal text lines (d="M8 …")
//     plus three leading bullet dots (d="M3 …h.01"), six <path> children whose d
//     attributes are byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true" and drop focusable; for inline mode the
//     wrapper component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning play/live_player block template and its "直播列表"
// navigation link are a separate component (a separate task). The component is
// not wired into any shared registry, route, menu or the pagebuilder sanitizer,
// and performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package listinline
