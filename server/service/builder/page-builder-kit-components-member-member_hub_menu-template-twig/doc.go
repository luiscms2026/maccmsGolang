// Package memberhubmenu implements the Page Builder component
// "member_hub_menu" (会员中心移动端 H5 高频入口菜单), the Go-native counterpart
// of the v11 component
// page-builder-kit/components/member/member_hub_menu/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/member_hub_menu/template.twig
//   - props schema: page-builder-kit/components/member/member_hub_menu/component.json
//   - styles:       page-builder-kit/components/member/member_hub_menu/style.css
//   - script:       page-builder-kit/components/member/member_hub_menu/script.js
//   - fixture:      page-builder-kit/components/member/member_hub_menu/fixtures/default.json
//   - icon include: page-builder-kit/shared/component_icon.twig (mode "inline")
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_url) and
//     app/common/service/template/v10compat/V10UrlBuilder.php (the user/* fixed
//     route table: user/buy, user/orders, user/mall, user/checkin, user/notify,
//     user/favs, user/plays, user/info, user/invite).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: a <nav class="member-hub-menu"
// data-component="member_hub_menu" data-lang-aria-label="member_hub_nav_aria"
// aria-label="会员中心导航"> wrapper carrying a fixed nine-entry <ul> list, one
// <li> per entry, each an <a> whose active entry carries the is-on modifier and
// aria-current="page".
//
// Faithful to the v11 template:
//   - the nine entries are hardcoded in template.twig (not designer props):
//     充值中心 (user/buy), 充值记录 (user/orders), 金币商城 (user/mall),
//     每日签到 (user/checkin), 消息中心 (user/notify), 我的收藏 (user/favs),
//     播放记录 (user/plays), 资料修改 (user/info), 邀请好友 (user/invite);
//   - active is resolved via the template's |default chain (p.active, then the
//     legacy top-level active, then the empty string — Twig |default treats
//     empty and undefined alike), so an empty or absent props.active falls back
//     to the legacy top-level active, then to the empty string;
//   - an entry is "on" iff the resolved active equals one of its match slugs
//     (Twig `active in it.match`; exact equality, not substring). The 充值中心
//     entry's match list is {upgrade, buy, pay, cards, benefits}; every other
//     entry matches its own single slug;
//   - the active entry gets class member-hub-menu__link is-on and
//     aria-current="page" (none of the entries defines a hash, so the v11
//     hash/aria-current branch always emits aria-current when on);
//   - each entry href is mac_url(it.url), the fixed /user/<x> routes from the
//     V10UrlBuilder FIXED table;
//   - each entry renders its leading icon through the shared
//     component_icon.twig wrapper in mode "inline" (component:
//     'member_hub_menu', class: 'member-hub-menu__svg'), so it emits
//     <span class="ts-icon ts-icon--inline ts-icon--<icon> member-hub-menu__svg"
//     aria-hidden="true">…inline svg…</span> inside
//     <span class="member-hub-menu__ico member-hub-menu__ico--<ico>">, followed
//     by the <span class="member-hub-menu__label" data-lang="<lang>"> label and
//     the trailing chevron-right arrow (<span class="ts-icon ts-icon--inline
//     ts-icon--chevron-right member-hub-menu__arrow" aria-hidden="true">);
//   - the nine inline icon bodies (icon-wallet/icon-receipt/icon-bag/
//     icon-calendar/icon-bell/icon-fav/icon-history/icon-id-card/
//     icon-user-plus) and the chevron-right arrow are reproduced verbatim from
//     their v11 .inline.twig files (see icons.go).
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url() results (rewrite routes etc.) are SSR/shared concerns, so Render
// receives them through Resolvers.URL with DefaultURL as the kit fallback. The
// style.css/script.js static assets are catalogued in the component.json
// metadata but not bundled here. The nine icon fragments are separate
// component slices (member_hub_menu-icons-*-inline-twig); this package does
// not import them — the template reproduces the exact wrapper markup that
// component_icon.twig emits and inlines the SVG bodies verbatim. The props
// sanitizer already lives in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["member_hub_menu"], active string + member_active trait);
// this package does not touch it or any shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package memberhubmenu
