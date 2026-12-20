// Package membershell implements the Page Builder component "member_shell"
// (会员中心壳层), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/member_shell/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/member/member_shell/template.twig
//   - props schema:  page-builder-kit/components/member/member_shell/component.json
//   - styles:        page-builder-kit/components/member/member_shell/style.css
//   - script:        page-builder-kit/components/member/member_shell/script.js
//   - fixture:       page-builder-kit/components/member/member_shell/fixtures/default.json
//   - own icons:     page-builder-kit/components/member/member_shell/icons/
//     (chevron-right.inline.twig, icon-search.inline.twig)
//   - shared partials (injected via Resolvers, not bundled here):
//     page-builder-kit/shared/component_icon.twig (mode "inline"),
//     page-builder-kit/shared/user_avatar.twig,
//     page-builder-components/member_hub_menu/template.twig,
//     page-builder-components/member_profile_card/template.twig,
//     page-builder-components/member_nav/template.twig,
//     page_builder/block.twig (slots.body children)
//   - bridge: app/common/twig/PageBuilderMacBridge.php (mac_url / mac_i18n_key)
//     and app/common/service/pagebuilder/PageScaffolder.php
//     (memberShellBlocks, the member/* route -> shell mapping).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema/Component, mirroring component.json), the
// render-time default chain plus strict validation (Validate), and the Go
// html/template render entrypoint (Render) reproducing the v11 markup: the
// outer <div class="pb-member-shell member-shell"> shell (data-component /
// data-member-active, the pb-member-shell--guest modifier for guests), the
// member-mnav header (back link + title, an optional plays-search toggle), the
// optional member-hub section (avatar + name + group + stats: 金币 and either
// 到期时间 or 未开通会员, then the member_hub_menu include), the member-main/
// member-card body (slots.body blocks or the raw member_body fallback), the
// member-side aside (member_profile_card + member_nav + upgrade promo), and the
// member-guest-redirect panel for logged-out visitors.
//
// Faithful to the v11 template:
//   - the default chains use Twig's `|default` filter: `p.active|default
//     (active|default('index'))`, `p.title|default(title|default('个人中心'))`,
//     `p.mnav_action|default(mnav_action|default(""))`, `user.user_id|default(0)`
//     — each resolves to the first defined-and-non-empty value;
//   - show_hub uses `is defined` (p.show_hub → legacy show_hub → active ==
//     "index"), so an explicit false is honored (the hub is dropped for
//     non-index member pages);
//   - require_login uses `|default(true)` rather than `is defined`: Twig's
//     `default` filter returns the default for any "empty" value and `false`
//     is empty, so the effective value is always true — the prop cannot
//     actually disable the login gate (a v11 quirk, reproduced faithfully and
//     locked by TestRenderRequireLoginFalseStillGates). The v11
//     PageScaffolder::memberShellBlocks emits require_login:false for
//     user/buy and user/upgrade, but the template's `|default(true)` defeats it;
//   - title_lang is p.title_lang → legacy title_lang → "". The template's
//     third fallback `(p.title is defined or title is defined) ? "" :
//     'user_grzx'` is dead code: `title` was already assigned by the preceding
//     `{% set title = … %}`, so `title is defined` is always true and the
//     'user_grzx' branch is unreachable — the data-lang on the sub-page title
//     is only emitted when title_lang is explicitly set and mac_i18n_key
//     still matches (reproduced faithfully);
//   - the hub branch hardcodes the title 个人中心 with data-lang="user_grzx"
//     regardless of props.title; only the non-hub branch uses the resolved
//     title with the conditional data-lang;
//   - the 到期时间 / 未开通会员 stat depends on the member group: it shows
//     the formatted user_end_time only when some user.group.group_id (or the
//     legacy user.group_id) exceeds 2 AND user_end_time is still in the future
//     relative to "now"; otherwise it shows 未开通会员 (v11 "会员组大于 2 才
//     显示到期", see commit 90f57b4);
//   - the search button only renders when mnav_action == "search".
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url() and the mac_i18n_key dictionary are SSR/shared concerns, injected
// through Resolvers (URL / I18nKey) with kit defaults. The member_hub_menu,
// member_profile_card and member_nav components are separate component tasks
// (not bundled); the shared user_avatar partial and the page_builder/block.twig
// slot renderer are shared SSR concerns, all injected through Resolvers with
// nil meaning "empty". The style.css/script.js static assets are catalogued in
// the component.json metadata but not bundled. The props sanitizer already
// lives in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["member_shell"]); this package does not touch it or any
// shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package membershell
