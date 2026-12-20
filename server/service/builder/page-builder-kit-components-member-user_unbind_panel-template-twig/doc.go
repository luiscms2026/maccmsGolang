// Package userunbindpanel implements the Page Builder kit component
// "user_unbind_panel" (账号解绑面板), the Go-native counterpart of the v11
// component page-builder-kit/components/member/user_unbind_panel/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_unbind_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_unbind_panel/component.json
//   - styles:       page-builder-kit/components/member/user_unbind_panel/style.css
//   - script:       page-builder-kit/components/member/user_unbind_panel/script.js
//   - channels:     app/common/util/MsgChannels.php (msg_channels() -> the
//     email/sms verification-channel availability flags)
//   - URLs:         app/common/service/template/v10compat/V10UrlBuilder.php
//     (user/unbind and user/bind fixed route table)
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props/Schema/Component,
// mirroring component.json "props": {}), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the member-card__head title,
// the unbind-page-card shell with data-component / data-url-unbind, the
// unbind-page-desc note, and the conditional email/phone unbind rows.
//
// Faithful to the v11 template:
//   - u_email = user.user_email defaulted to empty then trimmed, and u_phone
//     likewise (Config.User, trimmed with strings.TrimSpace at render time — a
//     whitespace-only value counts as "not bound" and renders the 绑定 link,
//     exactly like the Twig |trim feeding the u_email non-empty check);
//   - msg_ch = msg_channels() (Config.Channels) gates row visibility: a row is
//     shown when its channel is enabled OR the value is non-empty (the Twig
//     `msg_ch.email or u_email != empty` guard);
//   - a bound value renders the value plus a data-ac="email"/"phone" 解绑
//     button; an unbound value renders 暂无 plus a 绑定 link to
//     mac_url('user/bind', {ac: email|phone}) = "/user/bind?ac=…";
//   - data-url-unbind = mac_url('user/unbind') = "/user/unbind".
//
// Out of scope (integrator / shared infrastructure). The unbind submission
// (script.js POST /api/user/unbind with Bearer + current password), the
// user/bind and user/unbind routes themselves, the msg_channels() mail/sms
// config lookup, and the page-level base include that mounts this component are
// SSR/theme-layer concerns, so Render receives them through Config and
// Resolvers and degrades exactly as the v11 template does with empty defaults.
// The style.css/script.js static assets are catalogued in Component() but not
// bundled here. The shared sanitizer already declares user_unbind_panel in
// server/service/builder/pagebuilder (kitdata.go componentSchemas with an empty
// "{}" schema); this package is the render/schema twin and touches no shared
// registry, route, menu or migration, and performs no network/database/cache/
// filesystem access, so it builds and tests in a --network none container with
// GOPROXY=off.
package userunbindpanel
