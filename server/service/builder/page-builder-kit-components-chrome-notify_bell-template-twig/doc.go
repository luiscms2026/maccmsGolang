// Package notifybelltemplate implements the Page Builder "chrome" component
// notify_bell (头部消息铃铛/notification bell), the Go-native counterpart of
// the v11 designer-block template
// page-builder-kit/components/chrome/notify_bell/template.twig.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/chrome/notify_bell/template.twig
//   - component: page-builder-kit/components/chrome/notify_bell/component.json
//   - icon:      page-builder-kit/components/chrome/notify_bell/icons/icon-bell.inline.twig
//     (inlined below via the shared component_icon.twig wrapper, mode "inline")
//   - assets:    style.css (linked by the template) and script.js (declared in
//     component.json; loaded out-of-band and never inlined by the template)
//
// Scope. This package owns exactly one designer block (组件不等于整站): the
// static chrome markup of the notification bell plus the component identity
// metadata (Component) and the designer props schema (Schema). The v11
// component.json declares "props": {} — the bell has no designer-configurable
// props — so Schema returns an empty map by construction. The only dynamic
// slots in the template are render-time context, not designer props: the
// template base URL (maccms.path_tpl, defaulting to
// "/template/_shared/starter/") and the resolved notify-center link
// (mac_url('user/notify') → "/user/notify" under the default url_rule). Both
// are supplied by the SSR/bridge in Context and are HTML-escaped by
// html/template (attribute-context escaping plus URL-scheme filtering for the
// href), so there is no injection surface.
//
// Faithful to the v11 template:
//   - a <link rel="stylesheet"> to path_tpl + "page-builder-components/
//     notify_bell/style.css";
//   - the chrome root <div class="mac-notify-bell hd-notify"
//     data-component="notify_bell" data-mac-notify-bell> (the latter is the
//     script.js driver hook);
//   - a <button type="button" class="mac-notify-bell__btn hd-notify__btn"
//     aria-label="消息" data-lang-aria-label="notify_bell_aria"
//     aria-haspopup="menu" aria-expanded="false">;
//   - the icon rendered through the shared component_icon.twig wrapper in
//     mode "inline" with no label: a <span class="ts-icon ts-icon--inline
//     ts-icon--icon-bell hd-notify__ico" aria-hidden="true"> wrapping the
//     inline icon-bell SVG (the same 285-byte glyph owned by the icon-bell
//     fragment task; reproduced verbatim here so the template renders
//     standalone);
//   - a hidden badge <span class="mac-notify-bell__badge" hidden></span>;
//   - a hidden dropdown with head (i18n "消息中心" / "查看全部" linking the
//     notify center), an empty list, and a hidden "暂无消息" empty state.
//
// Out of scope (integrator / shared infrastructure). The script.js-driven
// [data-mac-notify-bell] runtime behavior (badge count, dropdown fill, polling),
// the style.css / script.js asset serving, the maccms.path_tpl / mac_url bridge
// values themselves (05-ssr), the i18n key resolution (data-lang-*), and any
// registry/route/menu/sanitizer wiring. The component is not wired into the
// pagebuilder sanitizer or any shared registry, and performs no network,
// database, cache or filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package notifybelltemplate
