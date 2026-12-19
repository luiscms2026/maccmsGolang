// Package cinemadetailstage implements the Page Builder "detail" component
// cinema_detail_stage (影院式详情顶栏), the Go-native counterpart of the v11
// component page-builder-kit/components/detail/cinema_detail_stage/template.twig
// plus its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:  page-builder-kit/components/detail/cinema_detail_stage/template.twig
//   - component: page-builder-kit/components/detail/cinema_detail_stage/component.json
//   - assets:    style.css and script.js (component.json assets; script.js is a
//     no-op "static hero" stub and is never inlined by the template)
//   - shared incl: page-builder-kit/shared/episode_remarks.twig (reproduced
//     inline for the remarks meta span)
//   - bridge: app/common/twig/PageBuilderMacBridge.php (mac_url_img /
//     mac_url_type / mac_url_vod_play / mac_txt_merge / mac_i18n_key) and
//     app/common/twig/ThemeExtension.php (the plain_text filter)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// component identity (Component / Schema, component.json "props"/"context"),
// and the Go html/template render entrypoint (Render) reproducing the v11
// markup: the media-hero header (backdrop, breadcrumb, poster, title + tags,
// meta row, intro, play action, score badge) and the sticky anchor tab bar
// (选集 / 简介 / 评论 / 推荐).
//
// Faithful to the v11 template:
//   - the whole component is guarded by obj.vod_id (config.Obj.VODID != 0); a
//     zero vod_id renders nothing (context.requires "obj.vod_id");
//   - component.json declares "props": {} — there are no designer props — so
//     Schema() returns an empty map by construction. The only render inputs are
//     the detail obj and the resolved mac_* URLs, both supplied by the
//     SSR/theme bridge in Config;
//   - intro_raw = plain_text(vod_blurb) ?: plain_text(vod_content), then sliced
//     to 200 characters with a trailing "…" when longer. plain_text mirrors
//     DisplayText::plain (entity decode up to 3 passes, strip HTML tags and
//     comments, NBSP/full-width-space to space, collapse whitespace, trim);
//   - the keyword tags come from mac_txt_merge(vod_class, vod_tag) split by
//     comma, sliced to the first 4 entries, then trimmed and filtered (empty
//     entries and entries equal to the trimmed type_name are dropped);
//   - hero_meta = [vod_year if non-zero, vod_area, vod_lang, {rm:vod_remarks}],
//     where the remarks span renders episode_remarks.twig inline (an episode-
//     count pattern such as "更新至第25集" becomes a data-lang/data-lang-arg
//     i18n span, anything else renders verbatim);
//   - the playable poster / play action are toggled by a non-empty resolved
//     PlayURL (mac_url_vod_play(obj, "first") is empty when vod_play_list is
//     empty); the no-play poster keeps the v11 literal href="javascript:;";
//   - the score badge renders only when vod_score is non-empty and neither
//     "0.0" nor "0";
//   - the 简介 tab appears only when vod_content is non-empty; 选集/评论/推荐
//     are always present.
//
// Dead variables in the v11 template are intentionally not modeled: the props
// and _tpl assignments at the top of template.twig are never read.
//
// Out of scope (integrator / SSR). The mac_url_img / mac_url_type /
// mac_url_vod_play URL shapes, the plain_text filter data source, the
// style.css/script.js asset serving, the i18n key resolution (data-lang-*),
// the vod_play_list resolution behind PlayURL, and any pagebuilder registry /
// route / menu / sanitizer wiring. The component is not wired into the
// pagebuilder sanitizer or any shared registry, and performs no network,
// database, cache or filesystem access, so it builds and tests in a
// --network none container with GOPROXY=off.
package cinemadetailstage
