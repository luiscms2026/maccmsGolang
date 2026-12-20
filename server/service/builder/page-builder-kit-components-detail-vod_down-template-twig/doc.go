// Package voddown implements the Page Builder component "vod_down" (下载地址/
// download panel), the Go-native counterpart of the v11 detail block
// page-builder-kit/components/detail/vod_down/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/vod_down/template.twig
//   - schema:    page-builder-kit/components/detail/vod_down/component.json
//   - styles:    page-builder-kit/components/detail/vod_down/style.css
//   - script:    page-builder-kit/components/detail/vod_down/script.js
//   - include:   page-builder-kit/components/list/empty_state/template.twig
//     (the empty download state, a separate component task)
//   - lazy_img:  page-builder-kit/twig/components.twig (the c.lazy_img macro)
//   - bridge:    app/common/twig/PageBuilderMacBridge.php
//     (mac_url_vod_detail, mac_url_img), app/common/twig/ThemeExtension.php
//     (mac_lazy_placeholder, plain_text → DisplayText::plain)
//   - data:      app/common/service/legacyapi/LegacyVodApiService.php
//     (parseSourceList: obj.vod_down_list shape {from, urls:[{name,url}]})
//
// Scope. This package owns exactly one component (组件不等于整站 — a component
// is not the whole site): the typed props schema (Props/Schema,
// component.json "props"), the component.json-equivalent metadata
// (Component()), and the Go html/template render entrypoint (Render)
// reproducing the v11 markup: the <div class="pb-vod-down"
// data-component="vod_down"> wrapper with the popedom gate, the per-source
// download list (player_info.show → from → 线路 label chain and the name →
// 资源 chain), the empty_state include and the 剧情介绍 intro panel (plain_text
// + 280-char slice).
//
// Faithful to the v11 template:
//   - show_intro defaults to true and is read with "is defined" semantics
//     (an explicit false turns the intro off; the absent key is true);
//   - the popedom gate renders when popedom.code > 1 (default 1): a
//     data-popedom-code attribute plus a message that carries
//     data-lang="vod_down_no_permission" only when no custom message is set;
//   - each source label is player_info.show, falling back to src.from, then
//     to the literal 线路 with data-lang="string_play_xl" (always emitted,
//     even empty);
//   - each download name falls back to 资源 with
//     data-lang="vod_down_resource_default"; the raw name/url are emitted in
//     the title attributes and the btn href falls back to "#";
//   - the empty list renders the empty_state include with the fixed props
//     vod_down passes (title 暂无下载资源 / vod_down_empty_title, cta
//     返回详情 / art_read_back_detail, cta_url mac_url_vod_detail(obj),
//     show_art true) — the included SVG body is reproduced verbatim;
//   - the intro body is plain_text(vod_content) ?: plain_text(vod_blurb),
//     sliced to 280 chars with a "…" suffix when longer, and the cover uses
//     the c.lazy_img shape (data-original = mac_url_img(vod_pic), src =
//     mac_lazy_placeholder(), alt = vod_name); when show_intro is off or the
//     cover is empty, the template renders the hidden lazy-img placeholder
//     span instead.
//
// Out of scope (integrator / other component tasks). mac_url_vod_detail,
// mac_url_img, mac_lazy_placeholder, plain_text and the popedom context are
// shared bridge/SSR concerns; Render receives their resolved values through
// Config (DetailURL / ImgURL / Placeholder) and reproduces plain_text inline
// (no PHP runtime). The empty_state include and the c.lazy_img macro are
// separate shared pieces (the former is its own component task); this package
// reproduces their fixed expansion for the vod_down call site. The
// style.css/script.js peer assets are catalogued in the component.json
// metadata but not bundled here. The component id and props schema already
// live in server/service/builder/pagebuilder kitdata.go (knownComponentIDs +
// componentSchemas["vod_down"]); this package is the render/schema twin, it
// touches no shared registry, route, menu, migration or sanitizer, and performs
// no network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package voddown
