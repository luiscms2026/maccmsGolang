// Package vipinline implements the Page Builder icon "vip"
// (会员/皇冠 crown glyph of the 会员中心首页 user_member_hub block), the
// Go-native counterpart of the v11 inline icon file
// page-builder-kit/components/member/user_member_hub/icons/vip.inline.twig.
//
// v11 reference (read-only PHP, not executed):
//   - inline body:  page-builder-kit/components/member/user_member_hub/icons/vip.inline.twig
//   - img variant:  page-builder-kit/components/member/user_member_hub/icons/vip.svg
//   - wrapper:      page-builder-kit/shared/component_icon.twig
//   - consumer:     page-builder-kit/components/member/user_member_hub/template.twig
//     (the 会员中心首页 hub block renders the crown three times in mode "inline":
//     line 21, the user-group name badge, include arguments { component:
//     'user_member_hub', name: 'vip', class: 'pb-member-hub__group-svg' };
//     line 53, the 用户组 stat icon with class 'pb-member-hub__stat-svg'; and
//     the 充值中心 quick entry at lines 86/92, whose quick[] array item
//     { url: 'user/buy', icon: 'vip', pack: 'user_member_hub', ... } is included
//     via { component: item.pack, name: item.icon, class:
//     'pb-member-hub__quick-svg' }).
//
// Scope. This package owns exactly one icon fragment (组件不等于整站): the
// static inline SVG body rendered for mode "inline", plus the icon identity
// metadata (Component) and the props schema (Schema). An icon is a
// designer-inert asset — it has no component.json and no props — so the props
// schema is empty by construction and Render emits a fixed SVG fragment with no
// dynamic interpolation, hence no escaping surface.
//
// Faithful to the v11 icon:
//   - a 48x48 stroke-only "vip crown" glyph: a single <path> whose d attribute
//     is byte-identical to v11 ("m24 5 5.6 11.4L42 18.2l-9 8.8 2.1 12.4L24
//     33.5 12.9 39.4 15 27l-9-8.8 12.4-1.8L24 5Z");
//   - root attributes focusable="false", xmlns="http://www.w3.org/2000/svg",
//     viewBox="0 0 48 48", fill="none"; the stroke/stroke-width/stroke-linejoin
//     presentation attributes live on the <path> (stroke="currentColor",
//     stroke-width="2.8", stroke-linejoin="round"), not on the root, so the
//     crown inherits currentColor for inline mode;
//   - the inline variant carries no aria-hidden attribute (the .svg img/current
//     variants add aria-hidden="true"; for inline mode the wrapper
//     component_icon.twig owns role/aria on its own <span>, and the enclosing
//     <span class="pb-member-hub__group-ico" aria-hidden="true"> in
//     user_member_hub/template.twig is a separate consumer-owned element).
//
// Out of scope (integrator / shared infrastructure). The mode=img <img> and
// mode=current <span> variants, the wrapping <span class="ts-icon ..."> with
// class/label/aria, and the maccms.path_tpl asset URL base all live in the
// shared component_icon.twig wrapper (a different piece), not in this icon
// fragment. The owning member/user_member_hub block template (its hero/vip/stat
// markup, the user group name badge, the 用户组 stat, the 充值中心 quick entry
// and the group_name/user_end_time logic), its script.js and style.css are
// separate pieces (separate tasks). The component is not wired into any shared
// registry, route, menu or the pagebuilder sanitizer, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package vipinline
