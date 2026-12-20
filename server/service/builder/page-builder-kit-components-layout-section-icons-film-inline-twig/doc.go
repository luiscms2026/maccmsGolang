// Package filminline implements the Page Builder icon "film" (电影/影片 图标),
// the Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/layout/section/icons/film.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/film.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/film.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/layout/section/template.twig
//     (line 91: {% set icon_name = 'film' %} — film is the default section
//     title icon; it is handed to the shared page-builder-kit/shared/sec_head.twig,
//     whose title-icon include at lines 5–9 passes { component: 'section',
//     name: icon_name|default('film'), mode: 'img' } to component_icon.twig.
//     The section title icon is thus rendered with mode 'img' (film.svg); the
//     .inline.twig fragment this package mirrors is the inline-variant sibling
//     that component_icon.twig would include in place of the .svg when mode is
//     'inline'. The sec_head.twig sort links at lines 28–32 use mode 'inline'
//     with the sort-* icons, not this film icon.)
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "film strip" glyph: one <rect> outline (the film
//     frame) and one <path> carrying the two sprocket-hole separators, whose
//     geometry attributes are byte-identical to v11;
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
// fragment. Other components own same-named "film" icons under their own
// icons/ sets (member/user_member_hub, play/manga_player, play/novel_player);
// those are separate fragments, not this one. The component is not wired into
// any shared registry, route, menu or the pagebuilder sanitizer, and performs
// no network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package filminline
