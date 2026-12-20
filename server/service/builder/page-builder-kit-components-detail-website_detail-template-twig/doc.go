// Package websitedetail implements the Page Builder kit component
// "website_detail" (网址详情：Logo + 资料 + 外链 + 介绍), the Go-native,
// self-contained counterpart of the v11 designer-block template
// page-builder-kit/components/detail/website_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/website_detail/template.twig
//   - component: page-builder-kit/components/detail/website_detail/component.json
//   - assets:    style.css (declared in component.json) and script.js (a static
//     stub; never executed server-side)
//   - icon:      page-builder-kit/components/detail/website_detail/icons/
//     channel-map.svg (rendered through the shared component_icon.twig wrapper
//     in mode "img")
//   - peer css:  page-builder-kit/shared/css/entity_detail.css
//     (component.json styleMode="peer_only")
//   - bridge:    app/common/twig/PageBuilderMacBridge.php (mac_url_img,
//     mac_url('website/index') → "/website", mac_url_type(obj.type),
//     mac_url_website_index(obj)), and app/common/twig/PageBuilderMacTwigExtension.php.
//
// Scope of this slice (组件不等于整站 — a component is not the whole site):
//
//   - the component identity (id/label_key/category/kind/palette/styleMode/
//     peer_styles/assets) and the props schema (show_intro boolean, default
//     true), mirroring component.json field-for-field;
//   - Render, which turns designer props + the resolved website object + the
//     breadcrumb/icon routes into the render model, reproducing the
//     template.twig `{% set %}` chain (cover, title, show_intro, visit_url);
//   - the `<div class="pb-entity-detail" data-component="website_detail">`
//     fragment: the breadcrumb (首页 / 网址 / [type_name] / website_name), the
//     entity header (logo <img>, <h1> title, the 地区/语言/备注 meta dl, the
//     访问网站 CTA with the channel-map icon), and the 网站介绍 panel
//     (website_content verbatim).
//
// Faithful to the v11 template:
//   - the component renders nothing when obj.website_id is 0 (the outer
//     `{% if obj.website_id|default(0) %}` guard);
//   - show_intro uses `is defined ? value : true` (not `|default`), so an
//     explicit false turns the intro off while an absent key defaults on;
//   - the logo is `mac_url_img(obj.website_logo|default(obj.website_pic|
//     default(”)))`: a non-empty website_logo wins, then website_pic, then an
//     empty src (the `default` filter only falls back on the empty string);
//   - the intro panel renders only when show_intro is on and
//     obj.website_content (defaulted to empty, then trimmed) is non-empty; the
//     body is emitted verbatim (v11 `obj.website_content|raw`);
//   - the 地区/语言/备注 meta rows are each emitted only when the corresponding
//     obj.website_* field is non-empty;
//   - the type breadcrumb segment renders only when obj.type.type_name is
//     non-empty; its href is mac_url_type(obj.type) (resolved by the SSR
//     bridge, Resolvers.TypeURL);
//   - the 访问网站 CTA renders whenever mac_url_website_index(obj) is non-empty.
//     v11 passes the whole obj row as the $param to macUrl('website/index'),
//     so the production href is `/website` (the static table) followed by a
//     query string built from obj's scalar fields (a v11 quirk, see below);
//     this package exposes it as Resolvers.VisitURL and defaults to the bare
//     `/website` base.
//
// Out of scope / not wired here (deferred to the integrator):
//
//   - mac_url_img (image-URL normalisation), mac_url_type (category-detail URL)
//     and mac_url_website_index (the CTA href) are shared/bridge concerns,
//     injected through Resolvers with kit defaults; the full macUrl query-string
//     expansion of the obj row is an SSR concern to reproduce exactly;
//   - style.css / script.js / entity_detail.css / channel-map.svg are static
//     peer assets, never executed or bundled here;
//   - the designer catalog / block sanitizer registration: the component id and
//     props schema already live in pagebuilder/kitdata.go (knownComponentIDs +
//     componentSchemas["website_detail"]) and scaffold.go (the website detail
//     preset {"show_intro":true}); this package is the render/schema twin and
//     touches no shared registry, menu, route or migration.
//
// The schema and renderer are pure in-memory (deterministic, no network,
// database, cache or filesystem access), so they build and test in a
// --network none container with GOPROXY=off.
package websitedetail
