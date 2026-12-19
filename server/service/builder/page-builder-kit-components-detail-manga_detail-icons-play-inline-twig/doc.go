// Package playinline implements the Page Builder icon "play"
// (漫画详情 "开始阅读"/read-now 播放图标), the Go-native counterpart of the v11
// inline icon file
// page-builder-kit/components/detail/manga_detail/icons/play.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/detail/manga_detail/icons/play.inline.twig
//   - img variant:  page-builder-kit/components/detail/manga_detail/icons/play.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/detail/manga_detail/template.twig
//     ({% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'manga_detail', name: 'play', class:
//     'media-hero__play-ico', mode: 'img' } %}; the img mode renders play.svg
//     via <img>, not this inline fragment — this fragment is the mode="inline"
//     body of the same glyph). The same solid-triangle glyph is also shipped
//     byte-identically under detail/vod_detail as its own component-dir copy;
//     this package owns only the manga_detail copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 solid "play triangle" glyph: a single <path> whose d attribute is
//     byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="currentColor" (solid fill, no stroke);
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
package playinline
