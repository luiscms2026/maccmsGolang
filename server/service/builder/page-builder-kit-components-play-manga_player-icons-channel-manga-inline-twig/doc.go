// Package channelmangainline implements the Page Builder icon "channel-manga"
// (漫画/manga 频道图标), the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/play/manga_player/icons/channel-manga.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/play/manga_player/icons/channel-manga.inline.twig
//   - img variant:  page-builder-kit/components/play/manga_player/icons/channel-manga.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/play/manga_player/component.json
//     (id manga_player, category play, kind player, props {}) and its
//     template.twig, which references this icon in the bottom navigation bar:
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'manga_player', name: 'channel-manga', class:
//     'manga-player__bar-ico' } %} (no mode argument → default "inline", so
//     this inline fragment is the one actually consumed). The same glyph is also
//     shipped byte-identically under member/plays_list (mode 'inline'),
//     layout/section (mode 'inline') and chrome/channel_strip (mode 'img'),
//     each as its own component-dir copy; this package owns only the
//     play/manga_player copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "book" glyph (an open book with spine and two text
//     lines): four <path> children whose d attributes are byte-identical to v11;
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
package channelmangainline
