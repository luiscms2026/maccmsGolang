// Package gridinline implements the Page Builder icon "grid" (宫格/选台器
// glyph), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/play/live_player/icons/grid.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/play/live_player/icons/grid.inline.twig
//   - img variant:  page-builder-kit/components/play/live_player/icons/grid.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/play/live_player/template.twig
//     ({% include "page-builder-components/_shared/component_icon.twig" with {
//     component: 'live_player', name: 'grid', class:
//     'live-player__bar-ico', mode: 'inline' } %} — the 选台器/频道宫格
//     toggle button in the live player's action bar; only rendered when
//     channels|length, i.e. the channel picker exists). The .inline.twig
//     fragment this package mirrors is the inline-variant body that
//     component_icon.twig includes when mode is 'inline'.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroked "2x2 grid" glyph: exactly four <rect> children whose
//     geometry attributes (x/y/width/height/rx) are byte-identical to v11
//     (a 2x2 array of 7x7 rounded squares);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round" — a stroke-only icon
//     (unlike the filled play glyph);
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <button data-mac-live-channels-open> 选台器 toggle, and
// the maccms.path_tpl asset URL base all live in the live_player template and
// the shared component_icon.twig wrapper (different pieces), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package gridinline
