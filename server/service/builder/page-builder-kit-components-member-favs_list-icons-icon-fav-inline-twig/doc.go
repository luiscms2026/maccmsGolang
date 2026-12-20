// Package iconfavinline implements the Page Builder icon "icon-fav"
// (收藏/书签 bookmark glyph), the Go-native counterpart of the v11 inline icon
// file page-builder-kit/components/member/favs_list/icons/icon-fav.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/favs_list/icons/icon-fav.inline.twig
//   - img variant:  page-builder-kit/components/member/favs_list/icons/icon-fav.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/favs_list/template.twig
//     ({% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'favs_list', name: 'icon-fav', class: 'member-fav__unfav-ico',
//     mode: 'inline' } %}; it decorates the
//     <button class="member-fav__unfav"> "取消收藏" (un-favorite) affordance
//     inside each <li class="member-fav"> row of the "我的收藏" favorites
//     list — the outline-bookmark glyph signals the per-row remove-from-
//     favorites action).
//
// The same glyph is shipped byte-identically under several other component
// copies (member/member_hub_menu, member/member_nav, member/user_member_hub,
// play/manga_player, play/novel_player, and shared/svg/icon-fav.inline.twig);
// this package owns only the favs_list copy.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "bookmark" glyph: a single <path> whose d attribute
//     is byte-identical to v11 ("M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the <button class="member-fav__unfav"> / "取消收藏" text
// and the script.js-driven [data-member-history-del] behavior, and the
// maccms.path_tpl asset URL base all live in the favs_list template and the
// shared component_icon.twig wrapper (different pieces), not in this icon
// fragment. The component is not wired into any shared registry, route, menu or
// the pagebuilder sanitizer, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package iconfavinline
