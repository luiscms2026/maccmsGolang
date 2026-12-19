// Package sitefooter implements the Page Builder component "site_footer"
// (页脚), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/site_footer/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/chrome/site_footer/template.twig
//   - props schema: page-builder-kit/components/chrome/site_footer/component.json
//   - styles:       page-builder-kit/components/chrome/site_footer/style.css
//   - script:       page-builder-kit/components/chrome/site_footer/script.js
//   - fixture:      page-builder-kit/components/chrome/site_footer/fixtures/default.json
//   - shared macros: page-builder-kit/shared/macros.twig (friend_link_item)
//     and page-builder-kit/shared/brand_logo.twig (default logo lockup)
//   - bridge:       app/common/twig/PageBuilderMacBridge.php
//     (mac_theme_design / mac_type / mac_link / mac_url_type / mac_url_img)
//   - footer normalizer: app/common/service/pagebuilder/PageBuilderFooterNormalizer.php
//     (already ported in server/service/builder/pagebuilder sanitize.go, not here)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component), the strict schema gate (Validate)
// and the Go html/template render entrypoint (Render) reproducing the v11
// markup: the stylesheet <link>, the
// <footer class="pb-site-footer pb-site-footer--{default|compact}"
// role="contentinfo"> wrapper with the accent bar, the brand (custom logo or
// the shared brand lockup), the nav (type links + explore/about/user groups in
// the default variant, a flat strip nav in compact), the custom-links and
// friend-links sections, and the copyright line.
//
// Faithful to the v11 template:
//   - variant coerces to "compact" only when exactly "compact", otherwise
//     "default" (template.twig lines 2-3);
//   - show_nav / show_friends / show_links default to true when the prop is
//     undefined (component.json defaults, template lines 4-6);
//   - copyright resolves props.copyright -> theme design footer_copyright ->
//     "© " + site_name (template lines 7-11);
//   - logo resolves props.logo -> theme design logo -> maccms.site_logo, and a
//     value that is empty or matches the default-logo markers renders the
//     shared brand lockup instead of an <img> (template lines 12-15 and the
//     inline brand_logo include);
//   - type_limit defaults to 6 and values < 1 clamp to 6 (template lines 20-21);
//   - the type link list is fetched from the footer's configured type_ids (in
//     order, cross-module) or from the top-level vod categories when none are
//     configured, sliced to type_limit with the "has more" flag toggling the
//     "全部分类" link (template lines 22-34, issue #1612);
//   - friend links come from mac_link (num 50, sorted by sort asc) and are
//     filtered exactly like the shared friend_link_item macro: a row is kept
//     only when it has a URL and either a logo (type 1) or a name (other
//     types) (template lines 35-41);
//   - custom links come from the theme design footer.links and keep only rows
//     with a non-empty text (template lines 42-47);
//   - the compact variant renders a strip nav (type links + 网站地图 / 留言 /
//     排行榜 / 专题) and a meta-line copyright, while the default variant
//     renders a full top (brand-col + 分类/探索/关于/用户 groups) and a bottom
//     copyright (template lines 50-193);
//   - the user group honours maccms.user_auth_external_url: when non-empty the
//     会员中心 / 收藏 links point at it with target=_blank rel=noopener
//     noreferrer, otherwise at the internal user/index and user/favs routes.
//
// Out of scope (integrator / other component tasks). The actual URL shapes of
// mac_url() / mac_url_type() / mac_url_img() results, the theme design config
// (mac_theme_design), the type rows (mac_type) and the friend links (mac_link)
// are SSR/shared data concerns, so Render receives their resolved values
// through Config. The props sanitizer for site_footer already lives in
// server/service/builder/pagebuilder (knownComponentIDs + componentSchemas +
// normalizeSiteFooter); this package does not touch it or any shared registry,
// route, menu or migration. It performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with
// GOPROXY=off.
package sitefooter
