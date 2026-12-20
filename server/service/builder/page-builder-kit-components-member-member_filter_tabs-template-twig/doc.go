// Package memberfiltertabs implements the Page Builder component
// "member_filter_tabs" (会员列表筛选 Tab), the Go-native counterpart of the
// v11 component page-builder-kit/components/member/member_filter_tabs/
// template.twig plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/member_filter_tabs/template.twig
//   - props schema: page-builder-kit/components/member/member_filter_tabs/component.json
//   - styles:       page-builder-kit/components/member/member_filter_tabs/style.css
//   - script:       page-builder-kit/components/member/member_filter_tabs/script.js
//   - fixture:      page-builder-kit/components/member/member_filter_tabs/fixtures/default.json
//   - bridge:       app/common/twig/PageBuilderMacBridge.php
//     (mac_module_label / mac_i18n_key / mac_url) and
//     app/common/service/template/v10compat/V10UrlBuilder.php
//     (the user/* fixed route table: user/index, user/favs, user/plays).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: a <nav class="member-tabs"
// data-component="member_filter_tabs"> wrapper carrying one <a> per tab
// (class member-tabs__link, is-on + aria-current="page" on the active tab,
// data-lang on localizable labels).
//
// Faithful to the v11 template:
//   - preset "favs" renders the five fixed tabs 全部/视频/小说/专题/漫画 with
//     action default "user/favs"; preset "plays" renders the four fixed tabs
//     全部/视频/小说/漫画 with action default "user/plays" (no 专题 tab);
//   - for the favs/plays presets the active tab is the URL param.mid (never the
//     compiled active_mid — the v11 comment "以 URL param.mid 为准，避免 PB 编译
//     把 active_mid 写死成 0"); for any other preset the active tab comes from
//     props.active_mid (or the legacy active_mid/current aliases);
//   - a non-empty custom items list (props.items / legacy items) overrides the
//     preset tab list entirely, with action default "user/index";
//   - mod defaults to the preset and adds the member-tabs--<mod> modifier;
//   - aria_label defaults to 筛选 and, only when neither props.aria_label nor
//     the legacy aria_label is defined, carries data-lang-aria-label
//     "str_shaixuan" (the localize hint for the default Chinese text);
//   - the 小说/漫画 module entry text follows mac_module_label(mid 2 / mid 12)
//     and drops its data-lang when the admin renamed the module (lang == "");
//   - a tab's data-lang is emitted only when its lang is non-empty and
//     mac_i18n_key(label, lang) is non-empty (the label still matches the
//     default zh text for that key);
//   - mid 0 links to mac_url(action) with no query; a non-zero mid links to
//     mac_url(action, {mid}) → "/action?mid=N".
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url() results, the module entry labels behind mac_module_label, the full
// strings_zh.properties behind mac_i18n_key, and the page-level base include
// that mounts this component are SSR/shared concerns, so Render receives them
// through Resolvers (URL / ModuleLabel / I18nKey) with kit defaults. The
// style.css/script.js static assets are catalogued in the component.json
// metadata but not bundled here. The props sanitizer already lives in
// server/service/builder/pagebuilder (kitdata.go
// componentSchemas["member_filter_tabs"]); this package does not touch it or
// any shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package memberfiltertabs
