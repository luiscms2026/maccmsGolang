// Package checkininline implements the Page Builder icon "checkin"
// (每日签到/日历打勾 glyph), the Go-native counterpart of the v11 inline icon
// file page-builder-kit/components/member/user_member_hub/icons/checkin.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/checkin.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/checkin.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     which includes this icon in two places, both via
//     {% include "page-builder-components/_shared/component_icon.twig" with
//     { component: 'user_member_hub', name: 'checkin', mode: 'inline' } %}:
//     the third stat tile (到期时间/会员状态) and the "每日签到" menu tile
//     { url: 'user/checkin', icon: 'checkin', label: '每日签到' }.
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "calendar with check mark" glyph: one <rect> (the
//     rounded calendar body) plus one <path> whose d carries four subpaths (the
//     left riser, right riser, month divider and the check mark), all
//     byte-identical to v11;
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none"; unlike the 24x24 member_hub_menu icons,
//     this icon has no stroke on the root — stroke="currentColor" and
//     stroke-width="3" live on each child element;
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, the member hub hero/stats/quick/menu layout and the
// [data-component="user_member_hub"] behavior all live in the user_member_hub
// template and the shared component_icon.twig wrapper (different pieces), not
// in this icon fragment. The component is not wired into any shared registry,
// route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package checkininline
