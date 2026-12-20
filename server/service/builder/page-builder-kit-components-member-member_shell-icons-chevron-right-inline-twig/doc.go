// Package chevronrightinline implements the Page Builder icon "chevron-right"
// (右箭头/right chevron glyph), the Go-native counterpart of the v11 inline
// icon file
// page-builder-kit/components/member/member_shell/icons/chevron-right.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/member_shell/icons/chevron-right.inline.twig
//   - img variant:  page-builder-kit/components/member/member_shell/icons/chevron-right.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/member_shell/template.twig
//     (the 会员中心壳层 back link <a class="member-mnav__back"> is rendered with
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'member_shell', name: 'chevron-right',
//     class: 'member-mnav__back-ico', mode: 'inline' } %}; it appears twice —
//     the show_hub=true branch pointing back to {{ maccms.path }} and the
//     show_hub=false branch pointing back to {{ mac_url('user/index') }}).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 24x24 stroke-only "right chevron" glyph: a single <path> whose d
//     attribute is byte-identical to v11 ("M9 18l6-6-6-6");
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
// fragment. The owning member/member_shell block template, its script.js and
// style.css (which rotates this right-pointing glyph into a back arrow via
// .member-mnav__back-ico) are separate pieces (separate tasks). The component
// is not wired into any shared registry, route, menu or the pagebuilder
// sanitizer, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package chevronrightinline
