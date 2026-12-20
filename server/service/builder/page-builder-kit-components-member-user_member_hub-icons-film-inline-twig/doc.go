// Package filminline implements the Page Builder icon "film"
// (电影/影片 film-strip glyph), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/member/user_member_hub/icons/film.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/film.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/film.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - owner:        page-builder-kit/components/member/user_member_hub/component.json
//     (id "user_member_hub", category "member").
//
// The "film" glyph is a shared 24x24 stroke-only icon shipped byte-identically
// under multiple component dirs: member/user_member_hub (this package),
// layout/section, play/manga_player and play/novel_player, each its own
// component-dir copy. This package owns only the user_member_hub copy. In the
// shipped user_member_hub template the member-hub tiles reference other
// user_member_hub icons (vip/coins/checkin/bell/benefits/points/profile/invite)
// via component_icon.twig; "film" is an available member-hub icon asset in the
// same icon set, selectable with
// { component: 'user_member_hub', name: 'film', mode: 'inline' }.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "film frame" glyph: one <rect> (the rounded film
//     frame) and one <path> carrying two vertical divider subpaths, all
//     byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 24 24", fill="none", stroke="currentColor", stroke-width="2",
//     stroke-linecap="round", stroke-linejoin="round";
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the user_member_hub hero/quick-nav/menu markup all live
// in the shared component_icon.twig wrapper and the user_member_hub template
// (different pieces), not in this icon fragment. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package filminline
