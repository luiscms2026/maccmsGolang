// Package userbindpanel implements the Page Builder component
// "user_bind_panel" (账号绑定), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/user_bind_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_bind_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_bind_panel/component.json
//   - styles:       page-builder-kit/components/member/user_bind_panel/style.css
//   - script:       page-builder-kit/components/member/user_bind_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_bind_panel/fixtures/default.json
//   - page shell:   app/web/controller/UserBindPage.php (GET /user/bind?ac=…,
//     assigns ac / bind_readonly / phone / email)
//   - bridge:       app/common/util/MemberTwigUser.php (user.user_phone /
//     user.user_email), app/common/util/MsgChannels.php (msg_channels),
//     app/common/util/ThemeRenderer.php (csrf_token injection),
//     app/common/twig/PageBuilderMacBridge.php (mac_url) and
//     app/common/service/template/v10compat/V10UrlBuilder.php (the user/* fixed
//     route table: user/info → /user/info, user/bind → /user/bind).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json — which
// declares no designer props, props = {}), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the member-card header
// (title 账号绑定), the bind-page-card wrapper (data-component="user_bind_panel",
// id="userBindRoot", data-url-info, data-readonly) and one of three mutually
// exclusive bodies — channel off, already bound (readonly), or the bind form.
//
// Faithful to the v11 template:
//   - the bind channel is `ac|default('email')`, so an empty ac renders the
//     email variant; `bind_ac == 'phone'` selects the phone labels/placeholders
//     and the bound-phone value field, anything else the email variant;
//   - the channel-off test mirrors the v11 `_ch_off` expression: the selected
//     channel is off when msg_ch.phone (phone) or msg_ch.email (email) is
//     false, and it takes precedence over bind_readonly (Twig if/elseif);
//   - the readonly branch renders the already-bound tip (phone/email), the
//     static readonly input showing user.user_phone / user.user_email, and the
//     "返回我的资料" back link to mac_url('user/info');
//   - the form branch renders the intro, the <form id="fm" method="post"
//     action="mac_url('user/bind')">, the hidden __token__ (csrf_token) and ac
//     (bind_ac) fields, the "to" input with the inline 获取验证码 button
//     (#btn_bind_send, data-lang="string_login_yzm"), the 验证码 input
//     (name="code", data-placeholder="user_place_yanzm",
//     autocomplete="one-time-code"), the 当前密码 input (name="user_pwd",
//     data-placeholder="user_place_current_pwd",
//     autocomplete="current-password") and the 确认绑定 submit button
//     (#btn_submit, data-lang="confirm_binding");
//   - the "to" input carries data-lang-placeholder (user_place_shouji /
//     user_place_email) while the code/password inputs carry data-placeholder
//     (user_place_yanzm / user_place_current_pwd), matching the v11 literals.
//
// Deliberately not modeled: the script.js client behaviour (send-code POST
// /api/user/bind/send-code, bind POST /api/user/bind, the 60s countdown, target
// validation and the bearer-token refresh) is browser-side and owned by the
// theme asset pipeline, not the SSR render. The render only emits the
// data-* / id / name contract those scripts key off (userBindRoot, #fm,
// #btn_bind_send, #btn_submit, data-readonly, data-url-info, the hidden ac and
// __token__ fields).
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - bind_readonly is a Go bool rendered as "1"/"0", matching Twig rendering
//     a PHP bool (bind_readonly|default(0)) for the data-readonly attribute;
//   - html/template escapes the bound phone/email, the CSRF token and the
//     resolved URLs contextually (see render.go), so a hostile value cannot
//     inject markup or an unsafe attribute/URL payload.
//
// Out of scope (integrator / other component tasks). The bind/unbind API
// endpoints (V07733 POST /api/user/bind/send-code, V07810 POST /api/user/bind,
// V07882 POST /api/user/unbind, D08 domain) and the D08/G07 bind-transfer
// service semantics are D08 concerns, not this template. The mac_url result
// shapes are SSR/shared, so Render receives them through Resolvers.URL with
// DefaultURL as the kit fallback. The style.css/script.js static assets are
// catalogued in the component.json metadata but not bundled here. The props
// sanitizer already lives in server/service/builder/pagebuilder (kitdata.go
// knownComponentIDs["user_bind_panel"] and componentSchemas["user_bind_panel"]
// = {}), and the scaffold already mounts the block for route "user/bind"
// (scaffold.go); this package does not touch either, nor any shared registry,
// route, menu or migration, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package userbindpanel
