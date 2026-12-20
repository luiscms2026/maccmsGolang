// Package userinvitepanel implements the Page Builder component
// "user_invite_panel" (会员中心 — 邀请好友), the Go-native counterpart of the
// v11 component
// page-builder-kit/components/member/user_invite_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_invite_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_invite_panel/component.json
//   - styles:       page-builder-kit/components/member/user_invite_panel/style.css
//   - script:       page-builder-kit/components/member/user_invite_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_invite_panel/fixtures/default.json
//   - maccms ctx:   app/common/service/template/v10compat/V10PageContext.php
//     (maccms.path hardcoded "/"); mac_url via app/common.php / the SSR bridge.
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json — which declares no designer props, `"props": {}`),
// the render-time default chain (Normalize) plus strict validation (Validate),
// and the Go html/template render entrypoint (Render) reproducing the v11
// markup: the 邀请好友 header and the .invite-page wrapper (data-component
// = "user_invite_panel", data-mac-user-invite, the data-api-base / data-reg-path
// / data-limit / data-text-no-code attributes), the 我的推广信息 card with the
// invite code (邀请码) and the two promotion links (推广链接 UID / 邀请码),
// the hidden 邀请奖励 reward card (hydrated client-side by script.js), and the
// invite-stats card (total count, loading/empty/table/mobile/pager shells).
//
// Faithful to the v11 template:
//   - api_base = maccms.path ~ "api.php" (Config.Path, the site base path; v11
//     hardcodes maccms.path to "/" so the default api_base is "/api.php", and a
//     subdir path like "/subdir/" yields "/subdir/api.php" — note user_invite_panel
//     concatenates directly, unlike order_list which trims and inserts "/");
//   - data-reg-path = mac_url('user/reg'), the 去查看 href = mac_url('user/notify'),
//     both resolved through Resolvers.URL with the kit DefaultURL fallback
//     (fixed /user/reg and /user/notify);
//   - the invite code renders invite_code|default("") into the .mac-invite-code
//     span;
//   - the UID promotion link renders href invite_link_uid|default('#') and text
//     invite_link_uid|default(""); the code promotion link follows the same
//     chain, and its whole row is hidden (style="display:none") when
//     invite_link_code is empty (v11 `{% if not invite_link_code|default("") %}`);
//   - the total stat renders total|default(0);
//   - everything else (the reward tiers, the invitee table rows, the mobile
//     list and the pager) is a fixed, client-side-hydrated shell — the v11
//     script.js boots on `[data-mac-user-invite]` and fetches
//     user/get_invite_list via data-api-base, so this package emits the empty
//     shell exactly as the template does.
//
// Fidelity notes (non-functional, semantic-equivalent differences from the
// literal v11 markup):
//   - the Twig `{# … #}` comment above the empty-state SVG is dropped (the
//     other Go page-builder components drop Twig comments);
//   - html/template contextually escapes every dynamic value (invite code and
//     link texts in text context; href / data-api-base / data-reg-path / notify
//     in URL/attribute context), so hostile member data cannot inject markup or
//     an unsafe URL scheme.
//
// Out of scope (integrator / shared infrastructure). The client-side hydration
// logic (script.js), the user/get_invite_list API endpoint it calls, the shared
// MacMemberList runtime, the mac_url route shapes (rewrite rules), the
// maccms.path value and the page-level base include that mounts this component
// are SSR/theme-layer concerns, so Render receives them through Config and
// Resolvers.URL and degrades exactly as the v11 template does with the kit
// defaults. The style.css/script.js static assets are catalogued in the
// component.json metadata but not bundled here. The shared sanitizer already
// declares user_invite_panel in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["user_invite_panel"] = {}, an empty schema); this package is
// the render/schema twin and touches no shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package userinvitepanel
