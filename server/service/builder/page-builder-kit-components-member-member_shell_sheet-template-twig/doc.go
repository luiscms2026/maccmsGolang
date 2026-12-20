// Package membershellsheet implements the Page Builder component
// "member_shell_sheet" (会员中心壳层 · sheet 变体), the Go-native counterpart
// of the v11 component
// page-builder-kit/components/member/member_shell_sheet/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/member_shell_sheet/template.twig
//   - props schema: page-builder-kit/components/member/member_shell_sheet/component.json
//   - styles:       page-builder-kit/components/member/member_shell_sheet/style.css
//   - script:       page-builder-kit/components/member/member_shell_sheet/script.js
//   - icons:        page-builder-kit/components/member/member_shell_sheet/icons/
//     (chevron-right.inline.twig, icon-search.inline.twig)
//   - shared:       page-builder-kit/shared/component_icon.twig,
//     page-builder-kit/shared/user_avatar.twig
//   - sub-blocks:   page-builder-kit/components/member/member_hub_menu/template.twig,
//     page-builder-kit/components/member/member_profile_card/template.twig,
//     page-builder-kit/components/member/member_nav/template.twig
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_i18n_key) and
//     app/common/service/template/v10compat/V10UrlBuilder.php
//     (the user/* fixed route table: user/index, user/upgrade).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component(), including the slots.body declaration), and
// the Go html/template render entrypoint (Render) reproducing the v11 markup:
// the <div class="pb-member-shell member-shell"> wrapper carrying the
// data-component/data-member-active attributes, the member-mnav header (back
// link + title + optional search action), the member-hub hero (avatar, name,
// group, points/expiry stats), the member-main body (slots.body or member_body),
// the member-side panel (profile card + member nav + VIP promo), and the
// member-guest-redirect panel for the not-logged-in state.
//
// Faithful to the v11 template:
//   - active = p.active → legacy active → "index"; title = p.title → legacy
//     title → "个人中心"; mnav_action = p.mnav_action → legacy mnav_action → "";
//   - title_lang = p.title_lang → legacy title_lang → ("" when p.title or legacy
//     title is defined, else "user_grzx"); the h1 data-lang is emitted only when
//     title_lang is non-empty AND mac_i18n_key(title, title_lang) is non-empty;
//   - show_hub uses "is defined" semantics (an explicit false is honored) and
//     defaults to (active == "index"); the hub section and the show_hub=false
//     back link (mac_url("user/index")) follow it;
//   - require_login defaults to true; see the note below about the v11
//     `|default(true)` coercion;
//   - the guest-redirect panel is shown for a not-logged-in visitor when
//     require_login is true, and renders either the external-auth links
//     (maccms.user_auth_external_url, trimmed, target=_blank) or the in-page
//     "#login" links;
//   - the second stats cell shows 到期时间 + the user_end_time formatted as
//     Y-m-d when user_end_time is in the future (relative to the injected clock),
//     otherwise 会员状态 + 未开通会员;
//   - slots.body (non-empty) is rendered through the Block renderer with pb_path
//     = path/body/j; otherwise the member_body raw fallback is injected verbatim
//     (the v11 `member_body|raw` contract).
//
// Injection points (not wired here, see Config). The shell composes four
// sub-blocks / shared partials that are separate component slices or SSR
// concerns, so Render receives them as renderers and injects their
// already-escaped HTML verbatim; a nil renderer degrades exactly as documented:
//   - Avatar (user_avatar.twig): nil renders the v11 fallback SVG span
//     (no uploaded portrait);
//   - HubMenu (member_hub_menu/template.twig), ProfileCard
//     (member_profile_card/template.twig), Nav (member_nav/template.twig):
//     nil renders nothing at that position (empty);
//   - Block (page_builder/block.twig): nil renders no slot children;
//   - I18nKey (mac_i18n_key): nil uses DefaultI18nKey (user_grzx → 个人中心).
//
// The member_hub_menu/member_profile_card/member_nav template slices and the
// shared user_avatar partial are separate tasks; this package neither imports
// them nor duplicates their markup.
//
// Documented difference from literal Twig. The v11 template writes
// `p.require_login|default(true)`. Twig's `default` filter falls back on any
// "empty" value, including `false`, so literal Twig coerces an explicit
// `require_login: false` back to true (Twig CoreExtension::testEmpty). The Go
// model keeps require_login as a *bool (nil = unset → true) and honors an
// explicit false, which is what the scaffold intends when it sets
// `require_login: false` for guest-accessible pages (user/buy, user/upgrade).
// This deviation is the only one from the literal `|default` coercion and is
// deliberate, not a silent rewrite.
//
// Out of scope (integrator / other component tasks). The resolved URL shapes
// of mac_url() results, the user portrait behind mac_get_user_portrait, the
// full strings_zh.properties behind mac_i18n_key, and the page-level base
// include that mounts this component are SSR/shared concerns, so Render
// receives them through Routes / User / renderers with kit defaults. The
// style.css/script.js static assets are catalogued in the component.json
// metadata but not bundled here. The props sanitizer already lives in
// server/service/builder/pagebuilder (kitdata.go
// componentSchemas["member_shell_sheet"]); this package does not touch it or
// any shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package membershellsheet
