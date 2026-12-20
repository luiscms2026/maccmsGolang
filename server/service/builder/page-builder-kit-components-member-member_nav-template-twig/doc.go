// Package membernav implements the Page Builder component "member_nav"
// (会员中心侧栏导航), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/member_nav/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/member_nav/template.twig
//   - props schema: page-builder-kit/components/member/member_nav/component.json
//   - styles:       page-builder-kit/components/member/member_nav/style.css
//   - script:       page-builder-kit/components/member/member_nav/script.js
//   - fixture:      page-builder-kit/components/member/member_nav/fixtures/default.json
//   - icon include: page-builder-kit/shared/component_icon.twig (mode "inline")
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_url) and
//     app/common/service/template/v10compat/V10UrlBuilder.php (the user/* fixed
//     route table: user/index, user/info, user/notify, user/dynamics, user/favs,
//     user/plays, user/buy, user/orders).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: a <ul class="member-nav__list"
// data-component="member_nav"> wrapper carrying a fixed eight-entry list, one
// <li> per entry, each an <a> whose active entry carries the is-on modifier and
// aria-current="page".
//
// Faithful to the v11 template:
//   - the eight entries are hardcoded in template.twig (not designer props):
//     会员中心 (user/index), 资料修改 (user/info), 消息中心 (user/notify),
//     我的圈子 (user/dynamics), 我的收藏 (user/favs), 播放记录 (user/plays),
//     充值中心 (user/buy), 充值记录 (user/orders);
//   - active is resolved via the template's |default chain (p.active, then the
//     legacy top-level active, then "index" — Twig |default treats empty and
//     undefined alike), so an empty or absent props.active falls back to the
//     legacy top-level active, then to "index";
//   - an entry is "on" iff the resolved active equals one of its match slugs
//     (Twig `active == 'x'` or `active in [...]`; exact equality, not
//     substring). The 播放记录 entry lights for plays OR downs; the 充值中心
//     entry lights for {upgrade, buy, pay, cards, benefits};
//   - aria-current="page" is a stricter subset than is-on: the 播放记录 entry
//     emits aria-current only for plays (not downs), and the 充值中心 entry only
//     for {upgrade, buy, pay} (not cards/benefits);
//   - the 充值中心 entry always carries the member-nav__link--vip modifier;
//   - each entry href is mac_url(it.url), the fixed /user/<x> routes from the
//     V10UrlBuilder FIXED table;
//   - each entry renders its leading icon through the shared component_icon.twig
//     wrapper in mode "inline" (component: 'member_nav', class:
//     'member-nav__svg'), so it emits
//     <span class="ts-icon ts-icon--inline ts-icon--<icon> member-nav__svg"
//     aria-hidden="true">…inline svg…</span> inside
//     <span class="member-nav__ico member-nav__ico--<ico>" aria-hidden="true">,
//     followed by the <span class="member-nav__label" data-lang="<lang>"> label;
//   - the eight inline icon bodies (icon-home/icon-id-card/icon-bell/icon-users/
//     icon-fav/icon-history/icon-wallet/icon-receipt) are reproduced verbatim
//     from their v11 .inline.twig files (see icons.go).
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url() results (rewrite routes etc.) are SSR/shared concerns, so Render
// receives them through Resolvers.URL with DefaultURL as the kit fallback. The
// style.css/script.js static assets are catalogued in the component.json
// metadata but not bundled here. The eight icon fragments are separate
// component slices (member_nav-icons-*-inline-twig); this package does not
// import them — the template reproduces the exact wrapper markup that
// component_icon.twig emits and inlines the SVG bodies verbatim. The props
// sanitizer already lives in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["member_nav"], active string + member_active trait); this
// package does not touch it or any shared registry, route, menu or migration,
// and performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package membernav
