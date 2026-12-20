// Package iconfavinline implements the Page Builder icon "icon-fav"
// (我的收藏/收藏书签 favorites bookmark glyph), the Go-native counterpart of the
// v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/icon-fav.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/icon-fav.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/icon-fav.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owning block: page-builder-kit/components/member/user_member_hub/template.twig
//     (the 会员中心首页 hero/quick-nav/tiles block). Note: the favs quick entry in
//     that template declares `pack: 'member_hub_menu'` and renders the 我的收藏 icon
//     via component: 'member_hub_menu', name: 'icon-fav', so the user_member_hub
//     copy is a shipped asset of this component's icon set rather than the favs
//     entry's own glyph. It is nevertheless a real v11 file (part of the 108
//     component-directory mapping), byte-identical to the shared glyph.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "bookmark/favorites" glyph: a single <path> whose d
//     attribute is byte-identical to v11
//     ("M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// The same 248-byte glyph is also shipped byte-identically under
// page-builder-kit/shared/svg/icon-fav.inline.twig,
// page-builder-kit/components/member/member_hub_menu/icons/icon-fav.inline.twig,
// page-builder-kit/components/member/member_nav/icons/icon-fav.inline.twig,
// member/favs_list, play/manga_player and play/novel_player icon copies; this
// package owns only the user_member_hub copy.
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/user_member_hub block template is a separate
// component (a separate task). The component is not wired into any shared
// registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package iconfavinline
