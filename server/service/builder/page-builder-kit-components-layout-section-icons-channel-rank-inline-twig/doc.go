// Package channelrankinline implements the Page Builder icon "channel-rank"
// (排行/rank 分区图标), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/layout/section/icons/channel-rank.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/layout/section/icons/channel-rank.inline.twig
//   - img variant:  page-builder-kit/components/layout/section/icons/channel-rank.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/layout/section/template.twig
//     (line 101: when props.icon == 'bar-chart' the section head sets
//     icon_name = 'channel-rank' and icon_mod = 'hot', then includes
//     page-builder-kit/shared/sec_head.twig with mode 'img'; the .inline.twig
//     fragment this package mirrors is the inline-variant sibling that
//     component_icon.twig would include in place of the .svg when mode is
//     'inline'). A different component (chrome/channel_strip) owns a
//     same-named channel-rank icon under its own icons/ set; that is a
//     separate fragment (a 3-bar "rank columns" glyph, stroke-width 2.25),
//     not this one.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "podium" (领奖台) glyph: six <path> children whose d
//     attributes are byte-identical to v11 (two laurel strokes, the base
//     line, the left and right podium posts, and the cup outline);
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
package channelrankinline
