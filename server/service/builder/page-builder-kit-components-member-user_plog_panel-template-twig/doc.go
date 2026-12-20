// Package userplogpanel implements the Page Builder component "user_plog_panel"
// (积分记录 / 金币流水面板), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/user_plog_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_plog_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_plog_panel/component.json
//   - styles:       page-builder-kit/components/member/user_plog_panel/style.css
//   - script:       page-builder-kit/components/member/user_plog_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_plog_panel/fixtures/default.json
//   - shared macros: page-builder-kit/twig/components.twig (paging)
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_url / mac_day),
//     app/common/twig/PageBuilderMacPaging.php (pageParam / urlPage),
//     app/common/twig/ThemeExtension.php (theme_lang), and
//     app/web/controller/UserCenterPages.php::plog() +
//     app/common/service/user/LegacyUserService.php::plogList() (the controller
//     that assigns list / __PAGING__ / param.filter for the /user/plog page).
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json — which declares no designer props, "props": {}),
// the render-time default chain plus strict validation, and the Go
// html/template render entrypoint (Render) reproducing the v11 markup: the
// filter tabs (全部 / 收入 / 支出, driven by param.filter), the per-row
// points-log items (remark-or-type-label title, the signed +/− points with the
// 积分 unit, the time) and the empty state, plus the shared paging footer.
//
// Faithful to the v11 template:
//   - the wrapper carries data-component="user_plog_panel" (class "pb-plog");
//   - the tabs link to mac_url('user/plog'), mac_url('user/plog', {filter:
//     'income'}) and mac_url('user/plog', {filter: 'expense'}); the active tab
//     (param.filter, trimmed) gains is-on + aria-current="page";
//   - each row's income/expense class is derived exactly as v11 does
//     (_pts > 0, or _pts == 0 with plog_type in {1,2,3,4,5,6,10,11,14,15,16}),
//     i.e. points sign wins for non-zero values and the type code only breaks
//     the zero-point tie (issue #1627: /user/plog hands a signed value);
//   - the title is p.plog_remarks (trimmed) when non-empty; otherwise the
//     _type_labels[plog_type] fallback with data-lang="user_plog_type_N";
//     otherwise an empty title (unknown/legacy type code);
//   - the points span renders the explicit "+"/"-" sign only for non-zero
//     values, the absolute value, and the 积分 unit (data-lang
//     "user_plog_points_unit");
//   - the time reproduces <time datetime="…date('c')…"> with the mac_day
//     visible text (Y-m-d H:i:s), both supplied through resolvers (UTC default);
//   - the empty state is a single <li> with 暂无金币记录 / 签到、充值或兑换后会
//     显示在这里 (user_plog_empty / user_plog_empty_hint), no SVG art;
//   - the paging footer reproduces the shared paging macro with the fixed
//     user_plog_panel opts (class "pg member-pg member-pg--plog", item_class
//     "member-pg__nav", num_class "member-pg__num", active_class "on"), shown
//     only when rows exist and record_total > 0 and page_total > 1.
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - dates default to UTC (v11's config default is Asia/Shanghai); the SSR
//     bridge supplies the site timezone through the DayFmt / ISOFmt resolvers;
//   - html/template escapes the RFC3339 offset "+" in the datetime attribute
//     and the explicit "+" sign of positive points in text context ("&#43;"),
//     which the browser decodes back to the same bytes when rendering;
//   - the tab / type / empty-state labels are emitted as the zh-Hans fallback
//     text plus their data-lang key (theme_lang falls back to the Chinese
//     literal when no language pack overrides it), the same convention the
//     other Go page-builder components already follow.
//
// Out of scope (integrator / shared infrastructure). The URL builder
// (mac_url('user/plog', {filter})), the date formatting (mac_day /
// |date('c')) and the language resolution (theme_lang) are SSR/theme/shared
// concerns: they are supplied through Resolvers and degrade gracefully when
// nil (the "/user/plog" clean URL default, UTC dates, the zh-Hans labels). The
// style.css/script.js static assets are catalogued in Component() but not
// bundled here (script.js is the v11 literal "/* no-op */"). The shared
// sanitizer already declares user_plog_panel in
// server/service/builder/pagebuilder (kitdata.go knownComponentIDs +
// componentSchemas["user_plog_panel"] = {}, an empty schema), and the scaffold
// wires it into the user/plog page (scaffold.go); this package is the
// render/schema twin and touches no shared registry, route, menu or migration,
// and performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package userplogpanel
