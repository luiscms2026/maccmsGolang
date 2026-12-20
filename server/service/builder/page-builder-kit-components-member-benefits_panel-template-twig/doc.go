// Package benefitspanel implements the Page Builder component "benefits_panel"
// (会员权益面板), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/benefits_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/member/benefits_panel/template.twig
//   - component: page-builder-kit/components/member/benefits_panel/component.json
//   - styles:    page-builder-kit/components/member/benefits_panel/style.css
//   - script:    page-builder-kit/components/member/benefits_panel/script.js
//     (a one-line comment stub, never inlined by the template)
//   - fixture:   page-builder-kit/components/member/benefits_panel/fixtures/default.json
//   - icons:     page-builder-kit/components/member/benefits_panel/icons/star.inline.twig
//     and page-builder-kit/components/member/member_hub_menu/icons/chevron-right.inline.twig
//     (both inlined via page-builder-kit/shared/component_icon.twig, mode=inline)
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json), the render-time default chain (NormalizeProps),
// and the Go html/template render entrypoint (Render) reproducing the v11
// markup. The component has two branches: a logged-in hero (会员身份 + 金币 +
// 到期时间 + 升级 CTA) and a guest prompt (请先登录 + 登录 link).
//
// Faithful to the v11 template:
//   - the single designer prop variant is the enum {default, minimal}, default
//     "default"; the template coerces anything other than "minimal" back to
//     "default" (`{% if variant != 'minimal' %}{% set variant = 'default' %}`),
//     so NormalizeProps maps any non-"minimal" value to "default";
//   - the branch is selected by user.user_id truthiness
//     (`{% if user.user_id|default(0) %}`): non-zero renders the hero, zero (or
//     absent) renders the guest prompt;
//   - the group name is user.group.group_name (empty → the 默认会员 fallback
//     `<span data-lang="pb_default_member">`), and the coins count is
//     user.user_points (default 0);
//   - the VIP status cell is "到期时间 + Y-m-d date" only when any of the
//     comma-separated group ids is greater than 2 AND user.user_end_time is
//     greater than the render-time now; otherwise it is "未开通会员 + 会员状态".
//     A non-numeric group-id token counts as 0 (PHP numeric coercion);
//   - the three data-lang i18n attributes are emitted unconditionally (the v11
//     template writes them verbatim, no mac_i18n_key gate), so no i18n resolver
//     is needed;
//   - the CTA and login links use mac_url('user/upgrade') / mac_url('user/login'),
//     fixed by the v11 macUrl() static table (Defaults: /user/upgrade and
//     /user/login); the SSR may override them via Routes;
//   - the two inline icons (star, chevron-right) are fixed SVG fragments wrapped
//     in the component_icon.twig ts-icon spans, reproduced verbatim.
//
// Out of scope (integrator / SSR). The mac_url routing and any timezone handling
// for the expiry date are SSR/theme concerns: v11 renders `_vip_end|date('Y-m-d')`
// with the PHP server timezone while this component formats the unix timestamp in
// UTC (formatDate); the SSR may pass an already-adjusted timestamp. The
// style.css/script.js static assets are catalogued in Component() but not bundled
// here. The shared sanitizer already declares benefits_panel with its props
// schema (server/service/builder/pagebuilder/kitdata.go knownComponentIDs and
// componentSchemas["benefits_panel"], and scaffold.go user/benefits); this package
// touches no shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package benefitspanel
