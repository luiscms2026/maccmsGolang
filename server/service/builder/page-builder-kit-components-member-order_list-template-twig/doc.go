// Package orderlist implements the Page Builder kit component "order_list"
// (会员充值记录列表壳), the Go-native counterpart of the v11 component
// page-builder-kit/components/member/order_list/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/order_list/template.twig
//   - props schema: page-builder-kit/components/member/order_list/component.json
//   - styles:       page-builder-kit/components/member/order_list/style.css
//   - script:       page-builder-kit/components/member/order_list/script.js
//   - fixture:      page-builder-kit/components/member/order_list/fixtures/default.json
//   - maccms ctx:   app/common/service/template/v10compat/V10PageContext.php
//     (maccms.path hardcoded "/", maccms.path_tpl = the theme asset base).
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props/Schema/Component,
// mirroring component.json), and the Go html/template render entrypoint
// (Render) reproducing the v11 markup. The v11 component is a data-inert shell:
// its component.json declares an empty props object ("props": {}), the Twig
// template reads no designer props, and the actual order rows are fetched and
// injected client-side by script.js (`[data-mac-user-orders]` hydrates from
// `order/get_list` via `data-api-base`). The Go component therefore emits the
// fixed shell exactly as v11 does — the <div data-component="order_list"
// data-mac-user-orders data-api-base="…"> wrapper, the 在线充值记录 header, the
// empty order <ul>, the 加载中~ placeholder, the empty pagination <div>, and the
// deferred script.js <script> tag — with only two dynamic values: the
// data-api-base URL and the script src base.
//
// Faithful to the v11 template:
//   - api_base = trim(maccms.path, "/") + "/api.php" (Config.Path, the site
//     base path; v11 hardcodes maccms.path to "/" so the default api_base is
//     exactly "/api.php", and a subdir path like "/subdir/" yields the relative
//     "subdir/api.php");
//   - the script src is PathTpl + "page-builder-components/order_list/
//     script.js" (Config.PathTpl, the theme asset base); the v11
//     maccms.path_tpl|default fallback is the empty string, so an unset
//     PathTpl yields the relative page-builder-components/order_list/script.js;
//   - both dynamic values are escaped contextually by html/template
//     (data-api-base in attribute context, script src in URL attribute
//     context), so a hostile Path or PathTpl cannot inject markup or a
//     javascript: URL.
//
// Out of scope (integrator / shared infrastructure). The client-side hydration
// logic (script.js), the order/get_list API endpoint it calls, the shared
// MacMemberList runtime, the maccms.path/path_tpl values themselves, and the
// page-level base include that mounts this component are SSR/theme-layer
// concerns, so Render receives Path and PathTpl through Config and degrades
// exactly as the v11 template does when they are empty. The style.css/script.js
// static assets are catalogued in Component() but not bundled here. The shared
// sanitizer already declares order_list in
// server/service/builder/pagebuilder (kitdata.go componentSchemas["order_list"]
// = {}, an empty schema); this package is the render/schema twin and touches no
// shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package orderlist
