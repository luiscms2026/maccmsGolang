// Package emptystate implements the Page Builder component "empty_state"
// (空态), the Go-native counterpart of the v11 component
// page-builder-kit/components/list/empty_state/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/list/empty_state/template.twig
//   - props schema:  page-builder-kit/components/list/empty_state/component.json
//   - styles:        page-builder-kit/components/list/empty_state/style.css
//   - script:        page-builder-kit/components/list/empty_state/script.js
//   - illustration:  page-builder-kit/components/list/empty_state/art.svg.twig
//   - fixture:       page-builder-kit/components/list/empty_state/fixtures/default.json
//   - bridge:        app/common/twig/PageBuilderMacBridge.php
//     (mac_i18n_key → the data-lang decision, mac_url_img → the image URL
//     resolution) and the maccms globals (path / path_tpl / pb_empty_illustration).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props"), the component.json-
// equivalent metadata (Component()), and the Go html/template render
// entrypoint (Render) reproducing the v11 markup: the
// <div class="pb-empty-state" data-component="empty_state" role="status">
// wrapper, the optional art block (the inline themeable SVG or an <img> when
// illustration resolves to "image"), the title paragraph, the optional hint
// paragraph and the optional CTA link.
//
// Faithful to the v11 template:
//   - title defaults to 暂无内容; when title_lang is empty and title is still
//     the default, title_lang falls back to string_empty_default
//     (template.twig line 2);
//   - preset is one of ""/filter/member/compact/developing/maintain; a
//     non-empty preset adds the pb-empty-state--<preset> modifier class;
//   - show_art uses `is defined ? value : true`, so an explicit false turns
//     the art block off while the absent key falls back to true;
//   - cta_url defaults to maccms.path (then "/"); cta_text and hint default to
//     "" and are omitted when empty;
//   - illustration defaults to pb_empty_illustration then "svg";
//   - the developing/maintain presets fall back to the kit
//     asset/img/ui/developing.webp / maintain.webp images (and force
//     illustration=image) when no image prop is set; illustration=image
//     without an image falls back to asset/img/ui/empty.webp;
//   - the image src resolution follows the v11 branches verbatim: absolute
//     (http/https/root/protocol-relative) values pass through, asset/ and
//     page-builder-components/ values are prefixed with path_tpl, and anything
//     else goes through mac_url_img (injected as ImgURL);
//   - data-lang is emitted for the title/hint/cta only when the i18n key is
//     non-empty AND mac_i18n_key(text, key) reports the text is still the
//     key's default Chinese (injected as LangKnown).
//
// Out of scope (integrator / other component tasks). The i18n dictionary
// behind mac_i18n_key and the upload/base-URL normalisation behind
// mac_url_img are shared/SSR concerns, so Render receives them as resolvers
// (LangKnown / ImgURL) and degrades gracefully when absent (no data-lang, raw
// image value), mirroring media_related_panel's resolver split. The
// style.css/script.js static assets are catalogued in the component.json
// metadata but not bundled here. The props sanitizer already lives in
// server/service/builder/pagebuilder (kitdata.go
// componentSchemas["empty_state"]); this package does not touch it or any
// shared registry, route, menu or migration, and performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package emptystate
