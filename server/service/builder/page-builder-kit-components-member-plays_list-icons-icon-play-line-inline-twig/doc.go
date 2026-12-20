// Package iconplaylineinline implements the Page Builder icon "icon-play-line"
// (播放/继续播放 play-line glyph), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/member/plays_list/icons/icon-play-line.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/plays_list/icons/icon-play-line.inline.twig
//   - img variant:  page-builder-kit/components/member/plays_list/icons/icon-play-line.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/member/plays_list/component.json
//     (id plays_list, category member, kind member; the show_clear prop belongs
//     to the template component, not to this icon).
//   - consumer:     page-builder-kit/components/member/plays_list/template.twig
//     references this icon twice with mode 'inline':
//     line 106: { component: 'plays_list', name: 'icon-play-line',
//     class: 'plays-list__play-ico', mode: 'inline' }
//     (the cover play-badge shown for a vod record with no progress);
//     line 139: { component: 'plays_list', name: 'icon-play-line',
//     class: 'plays-list__continue-ico member-history__continue-ico',
//     mode: 'inline' }
//     (the "继续播放" continue link for a vod record).
//     The same glyph is also shipped byte-identically under
//     member/favs_list/icons/icon-play-line.inline.twig,
//     shared/svg/icon-play-line.inline.twig and
//     detail/vod_detail/icons/play.inline.twig (the latter already has its own
//     Go package), each as its own component-dir copy; this package owns only
//     the member/plays_list copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 filled "play triangle" glyph: a single <path> child whose d
//     attribute is byte-identical to v11 (a right-pointing triangle);
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="currentColor" — a filled icon, with no
//     stroke/stroke-width/stroke-linecap/stroke-linejoin attributes (unlike the
//     stroke-only channel-manga/channel-art glyphs);
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <a class="plays-list__continue"> / <span
// class="plays-list__play-badge"> containers and the maccms.path_tpl asset URL
// base all live in the plays_list template and the shared component_icon.twig
// wrapper (different pieces), not in this icon fragment. The component is not
// wired into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package iconplaylineinline
