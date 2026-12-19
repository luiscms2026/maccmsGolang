// Package friendlinks implements the Page Builder kit component "friend_links"
// (友情链接), the Go-native counterpart of the v11 component
// page-builder-kit/components/chrome/friend_links/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/chrome/friend_links/template.twig
//   - props schema:  page-builder-kit/components/chrome/friend_links/component.json
//   - styles:        page-builder-kit/components/chrome/friend_links/style.css
//   - script:        page-builder-kit/components/chrome/friend_links/script.js
//     (empty IIFE only; no runtime behaviour)
//   - item macro:    page-builder-kit/shared/macros.twig (friend_link_item)
//   - feed:          app/common/twig/PageBuilderMacBridge.php macLink (mac_link)
//     which returns rows {link_id, link_name, link_url, link_logo, link_type}
//     from the `link` table (status=1, order sort asc, id asc, limit num).
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props (Props) with the component.json
// defaults and bounds, the component.json-equivalent metadata and props schema
// (Schema/Meta/Component), and the Go html/template render entrypoint (Render)
// that reproduces the v11 markup for the friend-links block.
//
// Faithful to the v11 template:
//   - props.num defaults to 50 and falls back to 50 when below 1
//     (`props.num|default(50) + 0` then `{% if num < 1 %}50{% endif %}`);
//     there is no upper clamp — num is handed straight to the mac_link limit,
//     while the [1,100] bound is the sanitizer/Validate contract;
//   - a link is dropped unless link_url is non-empty AND either (link_type==1
//     with a non-empty link_logo) or (link_type!=1 with a non-empty link_name);
//   - an empty (post-filter) list renders nothing (`{% if friend_links is not
//     empty %}`);
//   - every kept link renders rel="noopener noreferrer" target="_blank" and,
//     when link_name is non-empty, a title attribute;
//   - a type-1 link with a logo renders the image (class
//     pb-friend-links__link--logo + img.pb-friend-link-logo); a non-type-1 link
//     renders the link_name as text;
//   - the logo source keeps its http/https///`/` prefix and goes through the
//     image resolver otherwise (v11 mac_url_img);
//   - the block title is the fixed fallback "友情链接" with
//     data-lang="string_friend_link".
//
// Out of scope (integrator / shared infrastructure). The v11 template delegates
// to shared helpers: the mac_link feed fetch (status=1, order sort asc, id asc,
// limit num — already implemented as server/service/catalog/links public list)
// and mac_url_img for bare logo paths. These are SSR/catalog concerns, not this
// component's own template, so the already-fetched Link slice and the
// ImageResolver are handed to Render. The component is not wired into any
// shared registry, route, menu or the pagebuilder sanitizer (whose friend_links
// num schema already lives in server/service/builder/pagebuilder/kitdata.go
// componentSchemas["friend_links"]), and it performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package friendlinks
