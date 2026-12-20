// Package refreshinline implements the Page Builder icon "refresh"
// (统一内容列表「换一换」刷新图标), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/list/content_feed/icons/refresh.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/list/content_feed/icons/refresh.inline.twig
//   - img variant:  page-builder-kit/components/list/content_feed/icons/refresh.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/list/content_feed/component.json
//     (category "list"; the boolean `refresh` prop enables the "换一换" button).
//
// Note on the consumer. Unlike live_player (below), content_feed's own
// template.twig does not render this icon via component_icon.twig: its
// "换一换" button paints a different 4-path double-arrow glyph through a CSS
// mask data-URI (.pb-content-feed__refresh-ico in style.css). The
// refresh.inline.twig/refresh.svg pair is nonetheless shipped as the component's
// canonical icon asset in icons/. The same 2-path "rotate-cw" glyph is also
// shipped byte-identically under
// page-builder-kit/components/play/live_player/icons/refresh.inline.twig, which
// IS included by live_player/template.twig:137 via component_icon.twig with
// { component: 'live_player', name: 'refresh', mode: 'inline' }. This package
// owns only the content_feed copy (组件不等于整站).
//
// Scope. This package owns exactly one icon fragment: the static inline SVG
// body rendered for mode "inline", plus the icon identity metadata (Component)
// and the props schema (Schema). An icon is a designer-inert asset — it has no
// component.json of its own and no designer-configurable props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "rotate-cw" refresh glyph: two <path> children whose
//     d attributes are byte-identical to v11 (the circular arc/arrow, then the
//     arrowhead);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the content_feed "换一换" button/script.js-driven
// [data-pb-cf-refresh] behavior, and the maccms.path_tpl asset URL base all live
// in the content_feed template/script and the shared component_icon.twig wrapper
// (different pieces), not in this icon fragment. The component is not wired into
// any shared registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package refreshinline
