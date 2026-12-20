// Package usercashpanel implements the Page Builder component
// "user_cash_panel" (积分提现), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/user_cash_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_cash_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_cash_panel/component.json
//   - styles:       page-builder-kit/components/member/user_cash_panel/style.css
//   - script:       page-builder-kit/components/member/user_cash_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_cash_panel/fixtures/default.json
//   - page shell:   app/web/controller/UserTrade.php:106 (GET /user/cash, mounts
//     the user_cash_panel block inside the member shell; scaffold.go mounts it
//     for route "user/cash").
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — which
// declares no designer props, props = {}), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the
// <div id="mac-user-cash-root" data-component="user_cash_panel"
// data-api-base="…api.php"> shell, the member-card header (金币提现), the two
// cash tabs (我要提现 / 提现记录), the withdraw form (开户行 / 账号 / 收款人 /
// 金额 / 提交) and the empty history pane (loading hint, the
// data-mac-cash-list rows container and the data-mac-cash-page pager).
//
// Faithful to the v11 template:
//   - the template is entirely static except for the single dynamic value
//     data-api-base="{{ maccms.path }}api.php", reproduced as
//     maccms.path + "api.php" (literal Twig concatenation, no slash inserted);
//   - the withdraw tab (data-step="1") carries the active modifier and the
//     form pane (div.label-one) carries show-content while the history pane
//     (div.label-two) carries noshow-content — the v11 initial state; the
//     script.js toggles these at runtime and never reads a designer prop;
//   - the form action is the literal action="" and each of the four inputs
//     carries its exact name / data-lang-placeholder / placeholder contract
//     (cash_bank_name / cash_bank_no / cash_payee_name / cash_money) that
//     script.js reads when posting to /cash/create;
//   - the history pane's empty <ul data-mac-cash-list> and
//     <div data-mac-cash-page> containers are rendered empty — the list rows
//     and pager are fetched client-side by script.js, not by the SSR render.
//
// Deliberately not modeled: the script.js client behaviour (the tab switch,
// POST /cash/create, GET /cash/get_list, the 20-row paging and the login
// redirect) is browser-side and owned by the theme asset pipeline, not the SSR
// render. The render only emits the data-* / id / name contract those scripts
// key off (mac-user-cash-root, data-api-base, .label-item[data-step],
// .label-one/.label-two, #btn_submit, the four input names, data-mac-cash-list,
// data-mac-cash-page).
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup): none — the template is a single static shell plus one
// escaped attribute value; html/template escapes maccms.path in attribute
// context, so a hostile path cannot break out of the data-api-base attribute.
//
// Out of scope (integrator / other component tasks). The cash withdraw/create
// and cash history list API endpoints (D18 points/提现 service semantics), the
// member shell that mounts this block, and the style.css/script.js static
// assets are not this template. The props sanitizer already lives in
// server/service/builder/pagebuilder (kitdata.go knownComponentIDs /
// componentSchemas["user_cash_panel"] = {}), and the scaffold already mounts
// the block for route "user/cash" (scaffold.go); this package does not touch
// either, nor any shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package usercashpanel
