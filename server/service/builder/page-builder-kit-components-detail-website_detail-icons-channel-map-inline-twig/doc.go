// Package channelmapinline implements the Page Builder icon "channel-map"
// (网址详情/website-detail "访问网站"/visit-website 图标), the Go-native
// counterpart of the v11 inline icon file
// page-builder-kit/components/detail/website_detail/icons/channel-map.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/detail/website_detail/icons/channel-map.inline.twig
//   - img variant:  page-builder-kit/components/detail/website_detail/icons/channel-map.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/detail/website_detail/template.twig
//     (line 44: {% include "page-builder-components/_shared/component_icon.twig"
//     with { component: 'website_detail', name: 'channel-map', class:
//     'pb-entity-detail__cta-ico', mode: 'img' } %}; the img mode
//     renders channel-map.svg via <img>, not this inline fragment — this
//     fragment is the mode="inline" body of the same glyph). The same glyph is
//     also shipped byte-identically under chrome/channel_strip and
//     member/user_member_hub, each as its own component-dir copy; this package
//     owns only the website_detail copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "folded map" glyph: two <path> children whose d
//     attributes are byte-identical to v11 (the map outline plus its fold
//     lines);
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
package channelmapinline
