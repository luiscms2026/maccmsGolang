// Package usersocialpanel implements the Page Builder kit component
// "user_social_panel" (我的圈子 / 关系 / 私信社交面板), the Go-native
// counterpart of the v11 component
// page-builder-kit/components/member/user_social_panel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_social_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_social_panel/component.json
//   - styles:       page-builder-kit/components/member/user_social_panel/style.css
//   - script:       page-builder-kit/components/member/user_social_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_social_panel/fixtures/default.json
//   - shared partial: page-builder-kit/shared/empty_state_art.twig (the empty
//     state inlines this SVG)
//   - maccms ctx:   app/common/service/template/v10compat/V10PageContext.php
//     (maccms.path hardcoded "/").
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props/Schema/Component,
// mirroring component.json), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup. The v11 component is a data-inert shell:
// its component.json declares an empty props object ("props": {}), the Twig
// template reads no designer props, and the dynamics/following/messages
// workspace is hydrated client-side by script.js (`data-mac-social` drives the
// three `data-social-view` tabs, `data-social-list`, `data-social-pager` and
// `data-social-conversation`). The Go component therefore emits the fixed shell
// exactly as v11 does — the <div class="mac-social"
// data-component="user_social_panel" data-mac-social data-page="dynamics">
// wrapper, the 我的圈子 header, the three view tabs, the workspace with its
// section head / list / loading / empty state / pager, and the hidden
// conversation composer — with only two dynamic values: data-api-base and
// data-current-uid.
//
// Faithful to the v11 template:
//   - api_base = maccms.path ~ "api.php" (Config.Path, the site base path).
//     Unlike order_list, this template does NOT apply `|trim('/')`: it is a
//     plain concatenation `{{ maccms.path }}api.php`, so the v11 hardcoded
//     path "/" yields exactly "/api.php" and a subdir path keeps its trailing
//     slash ("/subdir/" → "/subdir/api.php");
//   - data-current-uid = user.user_id|default(0) (Config.UserID; 0 = guest),
//     rendered as a plain integer;
//   - the empty state inlines the shared empty_state_art SVG (class
//     pb-empty-state__svg status-page__art-svg) with the static title/hint
//     data-lang keys social_empty_dynamics / social_empty_dynamics_copy;
//   - both dynamic values are escaped contextually by html/template
//     (data-api-base in attribute context, data-current-uid as an integer),
//     so a hostile Path cannot inject markup or a javascript: URL.
//
// Deliberately not modeled: the template has no other dynamic expressions — no
// loops, no conditionals, no further mac_* bridge calls — so there is nothing
// else to resolve. The `hidden` boolean attributes on the empty state, pager
// and conversation blocks are static template content reproduced verbatim.
//
// Out of scope (integrator / shared infrastructure). The client-side hydration
// logic (script.js), the /api/social/* endpoints it calls, the shared
// MacMemberList runtime, the maccms.path value itself, the page-level base
// include that mounts this component (the member shell for route
// "user/dynamics" in pagebuilder/scaffold.go), and the actual social
// feed/relationship/private-message backend (D11) are SSR/theme/domain
// concerns, so Render receives Path and UserID through Config and degrades
// exactly as the v11 template does when they are empty (path "/", uid 0). The
// style.css/script.js static assets are catalogued in Component() but not
// bundled here. The shared sanitizer already declares user_social_panel in
// server/service/builder/pagebuilder (kitdata.go
// componentSchemas["user_social_panel"] = {}, an empty schema); this package is
// the render/schema twin and touches no shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package usersocialpanel
