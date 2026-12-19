// Package vodcarousel implements the Page Builder component "vod_carousel"
// (轮播 · 标准大图), the Go-native counterpart of the v11 component
// page-builder-kit/components/carousel/vod_carousel/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/carousel/vod_carousel/template.twig
//   - props schema:  page-builder-kit/components/carousel/vod_carousel/component.json
//   - styles:        page-builder-kit/components/carousel/vod_carousel/style.css
//   - script:        page-builder-kit/components/carousel/vod_carousel/script.js
//   - fixture:       page-builder-kit/components/carousel/vod_carousel/fixtures/default.json
//   - feed:          app/common/service/pagebuilder/PageBuilderPbFeed.php (mac_pb_feed)
//   - cover orient:  app/common/util/TypeCover.php (mac_type_cover)
//   - ads:           app/common/service/ThemeAdsService.php (ad_slot_rows /
//     ad_interleave / rowHtml via ThemeExtension ad_pic_html)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with defaults/validation, the component.json-equivalent schema
// (Schema/Meta), the feed contract (Item, FeedQuery/FeedResult mirroring
// mac_pb_feed), the component-specific feed plan derivation (Plan: the primary
// pass with the recommend level and the fill pass by fill_by) plus the
// fill-and-dedupe merge (MergeFill) that reproduces template.twig's inline
// `{% set %}` logic, and the Go html/template render entrypoint (Render) that
// reproduces the v11 markup for the big carousel (item + ad slides, dots,
// prev/next buttons).
//
// Faithful to the v11 template:
//   - empty item list renders nothing (v11 `{% if items is not empty %}`);
//   - bind==art emits `data-cover-kind="book"` on the root;
//   - a slide's vertical orient is only computed when the row has no distinct
//     wide image (pic_wide == pic): manga/art are always vertical; vod is
//     vertical only when its category cover orient is vertical
//     (mac_type_cover), via the injected CoverResolver;
//   - the first slide carries `is-on` and (item slides) `fetchpriority="high"`;
//     one dot per slide with `data-i` and a 1-based `aria-label`;
//   - the display image is pic_wide when present, else pic (v11
//     mac_url_img(vo.pic_wide|default(vo.pic))).
//
// Documented v11 discrepancy (not silently rewritten): component.json describes
// level as "设空则整段只按 by 排序" (empty level = sort by `by` only). In the
// current template.twig the value comes from `props.level|default('9')`, so an
// empty level falls back to "9" and the template's no-level else-branch is
// unreachable; the block sanitizer also drops an empty string prop. This
// package reproduces the template's actual behaviour (empty level -> "9") and
// keeps Plan's level=="" branch for structural parity, but level is never empty
// after Normalize. Also, the page scaffolder default for this component is
// by="hits" (server/service/builder/pagebuilder scaffoldDefaults), while the
// component.json and template.twig default is by="hits_month"; DefaultProps
// follows component.json/template ("hits_month").
//
// Out of scope (integrator / shared infrastructure). The v11 template calls the
// shared helpers mac_pb_feed (the actual data fetch), ad_slot_rows +
// ad_interleave (theme ad rows and the uniform carousel interleave, both in
// ThemeAdsService), ad_pic_html (the responsive ad <picture>/<img> HTML),
// mac_url_img (image URL rewrite) and mac_type_cover (category cover orient),
// and includes the shared page-level partial
// page-builder-components/_shared/cover_fit_prepaint.twig. None of these are
// duplicated here: Render receives an already-resolved []Slide (items and/or
// ads) and a CoverResolver, exactly like the page-level template consumes the
// already-interleaved `_slides` list. The component is not wired into any
// shared registry, route, menu or the pagebuilder sanitizer (whose vod_carousel
// schema lives in server/service/builder/pagebuilder kitdata.go), and it
// performs no network/database/cache/filesystem access, so it builds and tests
// in a --network none container with GOPROXY=off.
package vodcarousel
