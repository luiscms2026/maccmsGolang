// Package channeltopicinline implements the Page Builder icon "channel-topic"
// (专题/topic 频道图标), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/chrome/channel_strip/icons/channel-topic.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/chrome/channel_strip/icons/channel-topic.inline.twig
//   - img variant:  page-builder-kit/components/chrome/channel_strip/icons/channel-topic.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/chrome/channel_strip/template.twig
//     (line 70: {% include "page-builder-components/_shared/component_icon.twig"
//     with { component: 'channel_strip', name: 'channel-topic', class:
//     'bili-channel__ico-svg', mode: 'img' } %}; the .inline.twig fragment this
//     package mirrors is the inline-variant sibling that component_icon.twig
//     would include in place of the .svg when mode is 'inline'). A different
//     component (layout/section) owns a same-named channel-topic icon under its
//     own icons/ set; that is a separate fragment, not this one.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "topic grid" glyph: four <rect> children whose
//     x/y/width/height/rx attributes are byte-identical to v11 (a 2x2 grid of
//     rounded squares);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package channeltopicinline
