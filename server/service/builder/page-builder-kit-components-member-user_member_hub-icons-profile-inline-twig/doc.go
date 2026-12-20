// Package profileinline implements the Page Builder icon "profile"
// (会员中心「资料修改」/user/info "profile" glyph), the Go-native counterpart
// of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/profile.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/profile.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/profile.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     (the "更多服务" tiles array has {url: 'user/info', icon: 'profile',
//     label: '资料修改', lang: 'user_zlxg'}, rendered by the generic
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: tile.pack|default('user_member_hub'), name: tile.icon,
//     class: 'pb-member-hub__menu-svg', mode: 'inline' } %}). The .inline.twig
//     fragment this package mirrors is the inline-variant sibling that
//     component_icon.twig includes in place of the .svg when mode is "inline".
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface. (The owning component
// user_member_hub does carry a component.json, but its "props" object is empty
// in v11, so there is nothing configurable to surface here either.)
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "profile" glyph — a diamond/gear-like eight-pointed
//     badge outline (one <path>) with a centered circle (one <circle>) inside;
//     the path d and the circle cx/cy/r are byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none";
//   - unlike the 24x24 icons in this component set, this glyph carries
//     stroke="currentColor" and stroke-width="3" on each child element (not on
//     the root <svg>), the path uses stroke-linejoin="round" with no
//     stroke-linecap, and the circle carries only stroke/currentColor and
//     stroke-width (no linecap/linejoin);
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>). The .svg sibling
//     additionally drops the focusable="false" root attribute — that difference
//     belongs to the img/current variants, not this inline fragment.
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the user_member_hub hero/quick/menu markup and its
// script.js/style.css, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper and the user_member_hub template
// (different pieces), not in this icon fragment. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer, and
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package profileinline
