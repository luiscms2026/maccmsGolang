// Package channelartinline implements the Page Builder icon "channel-art"
// (文章/小说 article 频道图标), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/detail/art_detail_novel/icons/channel-art.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/detail/art_detail_novel/icons/channel-art.inline.twig
//   - img variant:  page-builder-kit/components/detail/art_detail_novel/icons/channel-art.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/detail/art_detail_novel/component.json
//     (id art_detail_novel, category detail, kind detail; props show_toc/show_intro
//     belong to the template component F00727, not to this icon). Unlike
//     art_detail/template.twig (which includes channel-art with mode 'img'),
//     art_detail_novel/template.twig has no channel-art include: the icon is a
//     designer-inert asset shipped with the component directory and, if ever
//     referenced, is selected by the shared component_icon.twig wrapper with
//     { component: 'art_detail_novel', name: 'channel-art', mode: 'inline' }.
//     The same glyph is also shipped byte-identically under chrome/channel_strip,
//     detail/art_detail, member/plays_list and play/novel_player, each as its own
//     component-dir copy; this package owns only the art_detail_novel copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "document with folded corner and three text lines"
//     glyph: five <path> children whose d attributes are byte-identical to v11;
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
package channelartinline
