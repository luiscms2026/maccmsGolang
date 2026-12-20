// Package usernotifypanel implements the Page Builder component
// "user_notify_panel" (消息中心/通知列表面板), the Go-native counterpart of the
// v11 component page-builder-kit/components/member/user_notify_panel/
// template.twig plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/member/user_notify_panel/template.twig
//   - props schema: page-builder-kit/components/member/user_notify_panel/component.json
//   - styles:       page-builder-kit/components/member/user_notify_panel/style.css
//   - script:       page-builder-kit/components/member/user_notify_panel/script.js
//   - fixture:      page-builder-kit/components/member/user_notify_panel/fixtures/default.json
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props / Schema / Component,
// mirroring component.json — which declares no designer props, props = {}), and
// the Go html/template render entrypoint (Render) reproducing the v11 markup.
// The v11 component is a data-inert shell: its component.json declares an
// empty props object ("props": {}), the Twig template reads no variables (no
// maccms.path / mac_url / props), and the actual notify rows are fetched and
// injected client-side by script.js (`[data-mac-notify-page]` hydrates the
// `#js-notify-list` list, the `#js-notify-empty` empty state and the
// `#js-notify-pager` pager from the user/notify API at runtime). The Go
// component therefore emits the fixed shell exactly as v11 does.
//
// Faithful to the v11 template:
//   - the root <div class="pb-notify" data-component="user_notify_panel">;
//   - the <div class="co-right" data-mac-notify-page
//     data-notify-collapse-chars="80"> driver hook (script.js reads the
//     collapse-chars override from this attribute);
//   - the mac-notify-toolbar with the seven type tabs (全部/公告/系统/订单/VIP/
//     活动/回复), the first (全部) active with aria-selected="true" and an empty
//     data-notify-type, and the 全部已读 mark-all link (id js-notify-mark-all);
//   - the empty <ul id="js-notify-list" class="mac-notify-list" role="list">
//     list placeholder;
//   - the hidden loading <p id="js-notify-loading" class="mac-notify-loading"
//     hidden data-lang="string_topic_feed_loading">加载中…</p>;
//   - the hidden empty state <div id="js-notify-empty" class="mac-notify-empty
//     pb-empty-state" hidden role="status"> inlining the themeable
//     pb-empty-state__art SVG illustration (colors follow --c-accent via
//     color-mix) and the 暂无消息 title (data-lang notify_empty);
//   - the hidden pager <div id="js-notify-pager" class="mac-notify-pager"
//     hidden></div> (the shared bili-paging wrapper is built by script.js).
//
// Because the template reads no variables, Render takes only an io.Writer and
// emits byte-identical markup on every call — there is no Config, no Props
// input and no escaping surface. The static style.css / script.js assets are
// declared in Component() (component.json assets) but are not inlined by the
// template (they are loaded out-of-band by the page shell, exactly as v11 does).
//
// Out of scope (integrator / shared infrastructure). The script.js-driven
// hydration (tab switching, list fill, collapse/expand, mark-all-read,
// paging), the user/notify API endpoints it calls, the shared MacMemberList
// runtime, the i18n key resolution (data-lang-*), the bili-paging shared
// partial, and the page-level base include that mounts this component are
// SSR/theme-layer concerns. The shared sanitizer already declares
// user_notify_panel in server/service/builder/pagebuilder (kitdata.go
// componentSchemas["user_notify_panel"] = {}, an empty schema); this package is
// the render/schema twin and touches no shared registry, route, menu or
// migration, and performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package usernotifypanel
