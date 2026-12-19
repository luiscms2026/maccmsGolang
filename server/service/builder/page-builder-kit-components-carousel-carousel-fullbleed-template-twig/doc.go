// Package carouselfullbleed implements the PageBuilder component
// "carousel-fullbleed" (轮播 · 全宽沉浸), the Go-native counterpart of the v11
// component page-builder-kit/components/carousel/carousel-fullbleed/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/carousel/carousel-fullbleed/template.twig
//   - props schema:  page-builder-kit/components/carousel/carousel-fullbleed/component.json
//   - styles:        page-builder-kit/components/carousel/carousel-fullbleed/style.css
//   - script:        page-builder-kit/components/carousel/carousel-fullbleed/script.js
//   - fixture:       page-builder-kit/components/carousel/carousel-fullbleed/fixtures/default.json
//   - feed:          app/common/service/pagebuilder/PageBuilderPbFeed.php (mac_pb_feed)
//   - cover orient:  app/common/util/TypeCover.php (mac_type_cover)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with defaults/validation and the component.json-equivalent
// schema (Schema/Meta), the feed contract the template consumes (Item,
// FeedQuery/FeedResult mirroring mac_pb_feed), and the Go html/template render
// entrypoint (Render) that reproduces the v11 markup for the fullbleed
// carousel.
//
// Faithful to the v11 template:
//   - empty item list renders nothing (v11 `{% if items is not empty %}`);
//   - bind==art emits `data-cover-kind="book"` on the section;
//   - the slide image is `pic_wide` falling back to `pic` (v11
//     `mac_url_img(vo.pic_wide|default(vo.pic))`);
//   - the vertical-cover orientation is only computed when there is no
//     distinct wide image (v11 defaults an absent pic_wide/pic to the empty
//     string and compares them, i.e. PicWide == Pic):
//     bind==manga or bind==art then always mark `data-cover-orient="v"`,
//     bind==vod only when its category cover orient is vertical (v11
//     mac_type_cover), via the injected CoverResolver; a distinct wide image
//     (pic_wide != pic) skips the orientation entirely;
//   - the first slide carries `is-on` and `fetchpriority="high"`; each slide
//     renders a title (h2) and an optional sub (p) from the item blurb
//     truncated to 80 runes (v11 `vo.blurb|slice(0, 80)`);
//   - one dot per item with `data-i` (0-based), `aria-label="第N张"`
//     (1-based), `data-aria-label="pb_dot_slide"` and
//     `data-lang-vars='{"n": N}'`; plus the prev/next nav buttons.
//
// Out of scope (integrator / shared infrastructure). The v11 template includes
// the shared partial page-builder-components/_shared/cover_fit_prepaint.twig;
// that is a page-level shared bundle (like pb_bundles.twig), not this
// component's own template, so it is intentionally not duplicated here. The
// image URL resolution done by mac_url_img (protocol/proxy/upload rewrite),
// the plain-text extraction of blurb (DisplayText::plain) and the actual
// mac_pb_feed data fetch are SSR/shared concerns: this package renders the
// already-resolved Item slice handed to Render. The component is not wired
// into any shared registry, route, menu or the pagebuilder sanitizer (whose
// carousel-fullbleed schema lives in server/service/builder/pagebuilder), and
// it performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package carouselfullbleed
