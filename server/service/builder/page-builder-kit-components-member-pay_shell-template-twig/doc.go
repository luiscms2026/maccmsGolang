// Package payshell implements the Page Builder component "pay_shell" (充值+VIP
// 收银台组合壳), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/pay_shell/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/pay_shell/template.twig
//   - props schema: page-builder-kit/components/member/pay_shell/component.json
//   - styles:       page-builder-kit/components/member/pay_shell/style.css
//   - script:       page-builder-kit/components/member/pay_shell/script.js
//   - fixture:      page-builder-kit/components/member/pay_shell/fixtures/default.json
//   - shared:       page-builder-kit/shared/{pay_tabs,recharge_panel,vip_panel,
//     pay_overlay,pay_icons_tpl}.twig (separate component/shared tasks, injected
//     here as pre-rendered panels)
//   - URLs:         app/common/service/template/v10compat/V10UrlBuilder.php
//     (user/* fixed route table: user/login, user/upgrade, user/orders,
//     user/cards, user/benefits)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup: the <div id="mac-user-buy-root"
// data-component="pay_shell"> shell carrying the data-default-tab / data-url-*
// / data-is-login / data-path-tpl / data-*-img-base attributes, the
// member-pay-links nav (充值记录/卡密充值/我的权益), the member-pay-panels
// wrapper, the conditional member-pay-service contact block, and the six entry
// <script defer> tags under pay_shell/assets/js/.
//
// Faithful to the v11 template:
//   - pay_default_tab = p.default_tab|default(pay_default_tab|default('recharge'))
//     (nested default chain, no clamp — an unknown non-empty value passes
//     through to data-default-tab, exactly as the template does; the shared
//     sanitizer drops it upstream, which Validate reports);
//   - pay_variant = p.variant|default('default') then clamped so any value other
//     than "minimal" (including "", "default" and unknown values) renders as
//     "default" → class member-pay-root--default;
//   - api_base = maccms.path|trim('/') ~ '/api.php'; _pb_shared_img and
//     _pay_shell_js are maccms.path_tpl (defaulting to empty) prefixed with
//     "page-builder-components/_shared/img/" / "page-builder-components/pay_shell/assets/js/"
//     respectively;
//   - data-is-login is user.user_id|default(0) truthiness → "1"/"0";
//   - the member-pay-service contact block renders only when
//     tplconfig.theme.contact.url (defaulting to empty) is non-empty, linking
//     to that URL with target=_blank rel=noopener noreferrer.
//
// Out of scope (integrator / other component tasks). The shared includes
// pay_tabs / recharge_panel / vip_panel / pay_overlay / pay_icons_tpl are
// separate inventory entries (page-builder-kit/shared/*) with their own tasks;
// Render receives them as already-escaped template.HTML panels (Resolvers.Panels)
// and inlines them verbatim at their fixed positions, exactly like the v11
// {% include %}. The mac_url() route shapes and maccms.path/path_tpl values are
// SSR/shared concerns, injected through Resolvers with kit defaults. The
// style.css/script.js static assets are catalogued in the component.json
// metadata but not bundled here. The props sanitizer already lives in
// server/service/builder/pagebuilder (kitdata.go componentSchemas["pay_shell"]);
// this package does not touch it or any shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package payshell
