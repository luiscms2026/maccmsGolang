// Package userinfopaneltemplate implements the Page Builder component
// "user_info_panel" (会员中心 — 资料修改 + 密码修改), the Go-native counterpart
// of the v11 component
// page-builder-kit/components/member/user_info_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_info_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_info_panel/component.json
//   - styles:       page-builder-kit/components/member/user_info_panel/style.css
//   - script:       page-builder-kit/components/member/user_info_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_info_panel/fixtures/default.json
//   - shared partial: page-builder-kit/shared/user_avatar.twig (synced to
//     page-builder-components/_shared/user_avatar.twig), included for the avatar
//   - bridge:       app/common/twig/PageBuilderMacTwigExtension.php
//     (msg_channels → app/common/util/MsgChannels.php; mac_url),
//     app/common/twig/PageBuilderMacBridge.php.
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — which
// declares no designer props, `"props": {}`), the render-time default chain
// (Normalize) plus strict validation (Validate), and the Go html/template
// render entrypoint (Render) reproducing the v11 markup: the pb-user-info
// wrapper (data-component="user_info_panel", id="mac-user-info-root" and the
// three data-url-* endpoints), a two-column grid with the profile form
// (资料修改: avatar, username, nick, QQ, security question/answer, the
// email/phone bind rows and the save button) and the password form
// (修改密码: old/new/confirm password with the eye-toggle buttons and the
// change-password button).
//
// Faithful to the v11 template:
//   - u = user|default({}) — the resolved member object; an absent user is
//     equivalent to an all-empty user (zero value), matching Twig's |default
//     on an undefined variable;
//   - email = u.user_email|default(""), phone = u.user_phone|default("");
//   - msg_ch = msg_channels() resolves to {email, phone} booleans (site mail
//     /sms channel configuration); the bind row renders iff
//     `msg_ch.email or email` (resp. phone) — i.e. either the channel is
//     enabled or the member already has a bound value;
//   - a bound value renders the static value plus the 解绑 js-unbind button
//     (data-ac="email"/"phone"); an unbound value renders the 未绑定 empty
//     marker plus the 绑定 link mac_url('user/bind')?ac=email|phone;
//   - the security answer input is always `value=""` — v11 deliberately does
//     not prefill user_answer (not a render read of the member object);
//   - both forms post to mac_url('user/info') and carry the csrf_token|default("")
//     hidden field; the wrapper's data-url-info/unbind/portrait come from
//     mac_url('user/info'|'user/unbind'|'user/portrait');
//   - the avatar is the shared page-builder-kit/shared/user_avatar.twig
//     partial included with uid u.user_id|default(0), class
//     'pb-user-info__avatar-img', size 96 and alt
//     u.user_nick_name|default(u.user_name|default("")). The partial's
//     uploaded-portrait/theme-default-avatar resolution is a shared SSR
//     concern (mac_get_user_portrait / mac_theme_design().default_avatar /
//     mac_url_img), so it is supplied through Resolvers.Avatar; a nil resolver
//     emits the partial's fallback branch (the inline pb-avatar-fallback SVG)
//     verbatim.
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - whitespace around the Go template conditionals differs from the Twig
//     render (the other Go page-builder components follow the same convention);
//   - html/template contextually escapes every member value in text/attribute
//     contexts (nick, QQ, question, username, email/phone static values, the
//     csrf token), so hostile member data cannot inject markup or an unsafe
//     URL scheme.
//
// Out of scope (integrator / shared infrastructure). The mac_url route shapes
// (rewrite rules etc.) are an SSR/shared concern, so Render receives them
// through Resolvers.URL with DefaultURL as the kit fallback (fixed /user/*).
// The msg_channels resolution (MsgChannels::from reading site mail/sms config)
// and the shared user_avatar.twig portrait/theme-avatar resolution are
// supplied as resolved inputs (Channels) / Resolvers.Avatar rather than
// re-read from site config here. The style.css/script.js static assets are
// catalogued in the component.json metadata but not bundled. This package
// does not touch any shared registry, route, menu or migration (the props
// sanitizer's componentSchemas["user_info_panel"] entry in
// server/service/builder/pagebuilder/kitdata.go is already empty and is left
// untouched), and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package userinfopaneltemplate
