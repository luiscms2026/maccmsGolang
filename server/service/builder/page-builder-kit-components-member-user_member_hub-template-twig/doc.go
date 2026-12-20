// Package usermemberhub implements the Page Builder component
// "user_member_hub" (会员中心首页 · 中性玻璃风仪表盘), the Go-native
// counterpart of the v11 component
// page-builder-kit/components/member/user_member_hub/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_member_hub/template.twig
//   - props schema: page-builder-kit/components/member/user_member_hub/component.json
//   - styles:       page-builder-kit/components/member/user_member_hub/style.css
//   - script:       page-builder-kit/components/member/user_member_hub/script.js
//   - fixture:      page-builder-kit/components/member/user_member_hub/fixtures/default.json
//   - icon include: page-builder-kit/shared/component_icon.twig (mode "inline")
//   - avatar include: page-builder-kit/shared/user_avatar.twig
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_url) and
//     app/common/service/template/v10compat/V10UrlBuilder.php (the user/* fixed
//     route table).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema — empty, the component.json "props" is {}), the
// component.json-equivalent metadata (Component()), and the Go html/template
// render entrypoint (Render) reproducing the v11 markup: a
// <div class="pb-member-hub" data-component="user_member_hub"> carrying a hero
// (decorations + profile link + VIP upgrade bar + three stats), a four-entry
// 快捷入口 quick nav and a seven-entry 更多服务 tile grid; for a zero user_id it
// renders the guest login redirect
// (<div class="pb-member-hub pb-member-hub--guest"> + 登录 link).
//
// Faithful to the v11 template:
//   - there are no designer props (component.json "props" is {}), so the block
//     is driven solely by the runtime user object and the fixed entry tables;
//   - the display name (_hub_name) is trim(user.user_nick_name), falling back
//     to user.user_name (untrimmed) when the nick is empty (Twig
//     `|default("")|trim` then the empty-string fallback);
//   - the hero group badge renders only when user.group.group_name is non-empty
//     (Twig `|default("")`); the 用户组 stat always renders, falling back to
//     the em dash "—" when the group name is empty (`|default("—")`);
//   - the 到期时间 / 未开通会员 stat depends on the member group: it shows the
//     formatted user_end_time only when some user.group.group_id (or the legacy
//     top-level user.group_id) exceeds 2 AND user_end_time is still in the
//     future relative to "now" (v11 "会员组大于 2 才显示到期", see commit
//     90f57b4); otherwise it shows 未开通会员;
//   - the four 快捷入口 entries and seven 更多服务 tiles are hardcoded in
//     template.twig (not designer props), each an <a> with href mac_url(url),
//     a leading inline icon through component_icon.twig (mode "inline") and a
//     data-lang label; the tiles also carry a trailing chevron-right arrow;
//   - the leading icons are inline SVG bodies from two packs — user_member_hub
//     (48x48: vip/coins/checkin/bell/benefits/profile/points/invite) and
//     member_hub_menu (24x24: icon-history/icon-fav/icon-receipt/chevron-right)
//     — reproduced verbatim in icons.go.
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url() results (rewrite routes etc.) are SSR/shared concerns, injected
// through Resolvers.URL with DefaultURL as the kit fallback. The shared
// user_avatar partial is injected through Resolvers.Avatar (nil = no avatar
// markup); the Twig `|date("Y-m-d")` timezone is injected through
// Resolvers.DateFmt (nil = UTC). The style.css/script.js static assets are
// catalogued in the component.json metadata but not bundled here. The
// user_member_hub-icon-* inline fragments are separate component slices
// (separate tasks); this package does not import them — the template
// reproduces the exact wrapper markup that component_icon.twig emits and
// inlines the SVG bodies verbatim. The props sanitizer already registers an
// empty schema in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["user_member_hub"] = {}); this package does not touch it or
// any shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package usermemberhub
