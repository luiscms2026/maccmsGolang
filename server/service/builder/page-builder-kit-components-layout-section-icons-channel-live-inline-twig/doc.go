// Package channelliveinline implements the Page Builder icon "channel-live"
// (直播/live 频道图标), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/layout/section/icons/channel-live.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/channel-live.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/channel-live.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/layout/section/template.twig
//     (lines 104-105: the section component's `icon` prop value "broadcast"
//     selects `icon_name = 'channel-live'` / `icon_mod = 'hot'`), then
//     page-builder-kit/shared/sec_head.twig (lines 5-9) includes
//     component_icon.twig with { component: 'section', name: 'channel-live',
//     class: 'bili-sec__ico-svg', mode: 'img' }. The .inline.twig fragment this
//     package mirrors is the inline-variant sibling that component_icon.twig
//     would include in place of the .svg when mode is 'inline' (the same body,
//     minus aria-hidden, with focusable="false"). The identical glyph is also
//     shipped byte-identically under chrome/channel_strip and play/live_player,
//     each as its own component-dir copy; this package owns only the
//     layout/section copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "broadcast/live" glyph: one <circle> center dot and
//     four concentric <path> arcs whose d attributes are byte-identical to v11;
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
// fragment. The owning layout/section block template and its sec_head.twig
// consumer are separate components (separate tasks). The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package channelliveinline
