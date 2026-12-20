// Package voddetailtemplate implements the Page Builder component "vod_detail"
// (视频详情一体块), the Go-native counterpart of the v11 component
// page-builder-kit/components/detail/vod_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:      page-builder-kit/components/detail/vod_detail/template.twig
//   - props schema:  page-builder-kit/components/detail/vod_detail/component.json
//   - styles:        page-builder-kit/components/detail/vod_detail/style.css
//   - script:        page-builder-kit/components/detail/vod_detail/script.js
//   - fixture:       page-builder-kit/components/detail/vod_detail/fixtures/default.json
//   - shared macros: page-builder-kit/shared/macros.twig (pb_cover_classes /
//     pb_cover_style) and page-builder-kit/twig/components.twig (episodes)
//   - shared partials: page-builder-kit/shared/component_icon.twig (mode "img"),
//     page-builder-kit/shared/episode_remarks.twig,
//     page-builder-kit/shared/comment_block.twig,
//     page-builder-components/theme_ads/template.twig
//   - bridge: app/common/twig/PageBuilderMacBridge.php (mac_url_img /
//     mac_url_type / mac_url_vod_play / mac_txt_merge / mac_i18n_key /
//     mac_user_fav_id / mac_user_like_id / mac_content_like_count) and
//     app/common/util/TypeCover.php (mac_type_cover)
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props / Schema / Component, mirroring component.json), the
// render-time default chain (Normalize) plus strict validation (Validate), and
// the Go html/template render entrypoint (Render) reproducing the v11 markup:
// the media-hero header (backdrop, breadcrumb, cover-shape poster, title +
// tags, stats, meta + updated date, intro, play / fav / like actions), the
// three theme_ads slots, the optional intro panel (raw vod_content), the
// optional 选集/下载 episode panels (the shared episodes macro with the vod
// opts), and the comment section (the shared comment_block partial).
//
// Faithful to the v11 template:
//   - the whole component is guarded by obj.vod_id (Context.VodID != 0); a zero
//     vod_id renders nothing (context.requires "obj.vod_id");
//   - the wrapper cover classes/style derive from the category cover
//     (mac_type_cover, TypeCover resolver) when present, else from the
//     card/ratio props (pb_cover_classes / pb_cover_style); data-cover-auto is
//     always "shape";
//   - intro_raw = plain_text(vod_blurb) ?: plain_text(vod_content), sliced to
//     200 characters with a trailing "…" when longer (the same DisplayText::plain
//     mirror as the other detail components);
//   - the keyword tags come from mac_txt_merge(vod_class, vod_tag) split by
//     comma, sliced to the first 4 entries, then trimmed and filtered (empty
//     entries and entries equal to the trimmed type_name are dropped);
//   - hero_stats = [hits (播放), hits_week (周榜)] each rendered only when
//     non-zero; their data-lang is emitted only when mac_i18n_key knows the key
//     (LangKnown resolver);
//   - hero_meta = [vod_area, vod_lang, {rm: vod_remarks}] preceded by the
//     updated date span (vod_time or vod_time_add formatted as Y-m-d); the
//     remarks span reproduces episode_remarks.twig inline (an episode-count
//     pattern like "更新至第25集" becomes a data-lang/data-lang-arg i18n span);
//   - the playable poster / play action are toggled by a non-empty resolved
//     PlayURL (mac_url_vod_play(obj, "first") is empty when vod_play_list is
//     empty); the no-play poster keeps the v11 literal href="javascript:;";
//   - the play action inlines the component_icon "img"-mode markup (a fixed
//     <img> whose src is path_tpl + page-builder-components/vod_detail/icons/
//     play.svg), the same SVG body the separate icons/play.inline.twig slice
//     owns;
//   - the fav/like actions always render with the mac_ulog data attributes
//     (data-type 2/6, data-mid 1, data-id vod_id, data-uid fav/like id or "");
//   - the intro panel appears only when show_intro (props, default true) and
//     vod_content is non-empty; vod_content is emitted raw (`|raw`, the same
//     CMS-admin trust boundary as v11);
//   - the 选集/下载 panels appear only when the respective list is non-empty
//     and reproduce the episodes macro: a data-group-count wrapper, one
//     "eps-g" group per source (group title only when there is more than one
//     group), and an "is-cur" marker on the group / episode matching
//     param.sid / param.nid; play episodes link via mac_url_vod_play(obj,
//     {sid,nid}) while download episodes link to the pre-resolved ep.url with
//     rel="nofollow";
//   - the comment section always renders (no guard), delegating the shared
//     comment_block partial to the Comment resolver with mid = comment_mid →
//     maccms.mid → 1 and rid = vod_id.
//
// Out of scope (integrator / shared infrastructure). The resolved image URL
// (mac_url_img), the type URL (mac_url_type), the first-play and per-episode
// play URLs (mac_url_vod_play), the fav/like ids and like count, the category
// cover (mac_type_cover), the i18n key lookup (mac_i18n_key) and the date
// filter (|date) are SSR/theme/shared concerns: they are supplied through
// Config (resolved fields / Resolvers) and degrade gracefully when nil (image
// unchanged, no data-lang, empty ad/comment slots, empty play URLs). The shared
// theme_ads component and comment_block partial are page-level shared pieces
// and are injected via Resolvers, not duplicated. The style.css/script.js
// static assets are catalogued in Component() but not bundled here. The
// component is not wired into any shared registry, route, menu or migration,
// and performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package voddetailtemplate
