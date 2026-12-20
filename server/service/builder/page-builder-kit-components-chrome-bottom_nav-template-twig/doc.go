// Package bottomnav implements the Page Builder component "bottom_nav"
// (移动端底部导航), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/bottom_nav/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/chrome/bottom_nav/template.twig
//   - props schema: page-builder-kit/components/chrome/bottom_nav/component.json
//   - styles:       page-builder-kit/components/chrome/bottom_nav/style.css
//   - script:       page-builder-kit/components/chrome/bottom_nav/script.js
//   - fixture:      page-builder-kit/components/chrome/bottom_nav/fixtures/default.json
//   - sanitizer:    app/common/service/pagebuilder/PageBuilderPropsSanitizer.php
//     (sanitizeBottomNavItems) and PageBuilderFooterNormalizer.php
//     (DEFAULT_BOTTOM_NAV_ITEMS) — already ported in
//     server/service/builder/pagebuilder sanitize.go, not here.
//   - bridge:       app/common/twig/PageBuilderMacBridge.php
//     (mac_module_label / mac_i18n_key).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Item, component.json "props": {items: array,
// trait bottom_nav_items}), the component.json-equivalent metadata
// (Component()), the strict schema gate (Validate) and the Go html/template
// render entrypoint (Render) reproducing the v11 markup: the wrapper
// <nav class="pb-bottom-nav" data-component="bottom_nav" data-pb-bottom-nav
// style="--pb-bnav-n: N" data-lang-aria-label="string_bottom_nav"> with one
// <a class="pb-bottom-nav__item"> per entry (sliced to 6, count clamped to
// [1,6]).
//
// Faithful to the v11 template:
//   - empty items fall back to the five kit defaults (home/video/novel/manga/me);
//   - an empty/absent id becomes "custom" (template.twig line 56); a custom id
//     with no href links to "#";
//   - the label is auto-derived from the id's known [i18n key, Chinese text]
//     pairs (only when the label is empty or equals the known Chinese text, so
//     a designer label like 片库 is never given a lang key — template.twig
//     lines 28-47);
//   - an empty label falls back to 菜单 + bottom_nav_menu_label;
//   - the 小说 / 漫画 default labels follow the admin top-level category rename
//     via mac_module_label (mid 2 / mid 12) and drop their lang key when
//     renamed;
//   - the icon is derived from the id when absent and coerced to "home" when
//     outside the allowed set;
//   - href "/" or "" means "use the id's default route" (home -> maccms.path,
//     video/vod/catalog -> vod/index, novel/art -> art/index, manga ->
//     manga/index, discover -> label/rank, me -> user/index or the external
//     member URL with target=_blank rel=noopener noreferrer);
//   - data-lang is attached only when mac_i18n_key(label, lang) matches, i.e.
//     the label is still the dictionary's default Chinese text (avoiding a
//     load-time text flash on customized labels).
//
// Validation. Validate mirrors the sanitizer's id whitelist /^[a-z0-9_-]+$/i
// (case-insensitive: mixed-case ids such as "Home"/"A1" pass), and trim()
// reproduces Twig's `|trim` (PHP trim()'s ASCII character set) rather than
// Go's Unicode-aware strings.TrimSpace.
//
// Out of scope (integrator / other component tasks). The actual URL shape of
// mac_url() results, the full kit i18n dictionary behind mac_i18n_key, the DB
// top-category lookup behind mac_module_label and the page-level base.twig
// include that mounts this component are SSR/shared concerns, so Render
// receives their resolved values through Config. The props sanitizer
// (sanitizeBottomNavItems, including the icon whitelist and the 6-row cap)
// already lives in server/service/builder/pagebuilder kitdata.go/sanitize.go;
// this package does not touch it or any shared registry, route, menu or
// migration. It performs no network/database/cache/filesystem access, so it
// builds and tests in a --network none container with GOPROXY=off.
package bottomnav
