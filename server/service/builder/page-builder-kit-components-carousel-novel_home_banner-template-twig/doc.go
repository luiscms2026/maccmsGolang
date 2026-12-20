// Package novelhomebanner implements the PageBuilder component
// "novel_home_banner" (轮播 · 图文焦点), the Go-native counterpart of the v11
// component page-builder-kit/components/carousel/novel_home_banner/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/carousel/novel_home_banner/template.twig
//   - props schema:  page-builder-kit/components/carousel/novel_home_banner/component.json
//   - styles:        page-builder-kit/components/carousel/novel_home_banner/style.css
//   - script:        page-builder-kit/components/carousel/novel_home_banner/script.js
//   - fixture:       page-builder-kit/components/carousel/novel_home_banner/fixtures/default.json
//   - feed:          app/common/service/pagebuilder/PageBuilderPbFeed.php (mac_pb_feed)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with defaults/validation and the component.json-equivalent
// schema (Schema/Meta), the feed contract the template consumes (Item,
// FeedQuery/FeedResult mirroring mac_pb_feed), and the Go html/template render
// entrypoint (Render) that reproduces the v11 markup for the horizontal
// book-cover banner (cover + title + blurb + CTA per slide, prev/next arrow
// buttons when there is more than one slide).
//
// Faithful to the v11 template:
//   - empty item list renders nothing (v11 `{% if banner_list is not empty %}`);
//   - the bind default is "art" (the v11 template defaults bind to 'art', not
//     vod), the sort default is "hits_week" and the count default is 6;
//   - the prev/next arrow buttons render only when the list has more than one
//     item (v11 `{% if banner_list|length > 1 %}`);
//   - each slide shows the cover (pic), the name, and the blurb truncated to 42
//     runes with a trailing "…" only when the original is longer (v11
//     `a.blurb|slice(0, 42)` + `a.blurb|length > 42`), or the localized fallback
//     "精选推荐" when the blurb is absent;
//   - the CTA label and its i18n key are derived from bind (art → "立即阅读" /
//     manga_spot_read, manga → "开始阅读" / manga_read_now, vod → "立即观看" /
//     novel_banner_cta_watch).
//
// Documented v11 discrepancy (not silently rewritten): the v11 template reads
// `p.cta|default(...)` and `p.cta_lang|default(...)` so a caller-supplied
// override would be honoured, and the CTA span's `data-lang` is emitted only
// when `mac_i18n_key(cta, cta_lang)` is non-empty (i.e. the CTA text is still
// the default-Chinese value for that key). component.json declares no
// cta/cta_lang props (only bind/type/num/by), so a sanitized block can never
// pass an override; with the bind-derived defaults the text always equals the
// default-Chinese value and `mac_i18n_key` always returns the key. This package
// therefore derives cta/cta_lang purely from bind and always emits data-lang,
// the same simplification the sibling manga_home_spotlight component applies.
//
// Out of scope (integrator / shared infrastructure). The v11 template calls the
// shared helpers mac_pb_feed (the actual data fetch), mac_url_img (image URL
// rewrite) and mac_i18n_key (language-pack lookup). None of these are
// duplicated here: Render receives an already-resolved []Item whose Pic is the
// mac_url_img result, exactly like the page-level template consumes the feed's
// list. The component is not wired into any shared registry, route, menu or the
// pagebuilder sanitizer (whose novel_home_banner schema lives in
// server/service/builder/pagebuilder kitdata.go), and it performs no
// network/database/cache/filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package novelhomebanner
