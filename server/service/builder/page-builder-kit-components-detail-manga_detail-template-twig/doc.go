// Package mangadetail implements the Page Builder component "manga_detail"
// (漫画详情：cinema hero + 章节 + 简介), the Go-native counterpart of the v11
// component page-builder-kit/components/detail/manga_detail/template.twig plus
// its component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/detail/manga_detail/template.twig
//   - props schema: page-builder-kit/components/detail/manga_detail/component.json
//   - styles:       page-builder-kit/components/detail/manga_detail/style.css
//   - script:       page-builder-kit/components/detail/manga_detail/script.js
//   - fixture:      page-builder-kit/components/detail/manga_detail/fixtures/default.json
//   - cover macro:  page-builder-kit/shared/macros.twig (pb_cover_classes,
//     pb_cover_style) + app/common/util/TypeCover.php (mac_type_cover)
//   - icon include: page-builder-kit/shared/component_icon.twig
//     ({component:'manga_detail', name:'play', mode:'img'})
//   - remarks:      page-builder-kit/shared/chapter_remarks.twig (kind='manga')
//   - bridge:       app/common/twig/PageBuilderMacBridge.php (mac_type_cover,
//     mac_url_img, mac_url_manga_play, mac_txt_merge, mac_module_label,
//     mac_i18n_key, mac_url, mac_url_type, mac_user_fav_id,
//     mac_user_like_id, mac_content_like_count).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props (Props) with scaffold defaults + strict validation, the
// component.json-equivalent schema (Schema/Meta), and the Go html/template
// render entrypoint (Render) that reproduces the v11 markup: the
// <div class="pb-manga-detail cinema-stage" data-component="manga_detail">
// wrapper with a cinema media-hero (breadcrumb, poster, title/type/keyword
// tags, 阅读/周榜 stats, author/remarks meta, intro line, read progress,
// 开始阅读/收藏/点赞 actions) and the 章节/简介 panels.
//
// Faithful to the v11 template:
//   - a manga_id of 0 renders nothing ({% if obj.manga_id|default(0) %});
//   - show_chapters / show_intro fall back to true via "is defined" (an
//     explicit false is honored); card defaults to poster-v and ratio to "3-4"
//     via the scaffold (component.json's designer ratio default is "default");
//     when card is present but ratio is absent, ratio stays empty and the
//     cover macros resolve it to "default" ({% elseif p.card is not defined %});
//   - the cover classes/style derive from the subject's category cover
//     (mac_type_cover) when present (orient h -> poster-h, v -> poster-v),
//     else from the card/ratio props (pb_cover_classes / pb_cover_style);
//   - the hero intro line is plain_text(manga_blurb) ?: plain_text(manga_content)
//     sliced to 200 runes with a "…" ellipsis (the ?: uses Twig truthiness);
//   - the keyword tags are mac_txt_merge(manga_class, manga_tag) split on ",",
//     sliced to the first 4 RAW elements, then trimmed and filtered, excluding
//     the trimmed type name and any "0"/empty element ({% for tag in
//     class_tags|slice(0, 4) %}); the type tag links to mac_url_type(obj.type)
//     and is shown only when the type name is truthy;
//   - the 阅读/周榜 stats appear only for non-zero manga_hits/manga_hits_week;
//   - the meta row shows "更新 Y-m-d" (manga_time preferred over
//     manga_time_add), the author, and manga_remarks rendered through the
//     chapter_remarks fragment (共N话/更新至N话/连载至N话 get a data-lang key
//     and data-lang-arg count); author/remarks use Twig "{% if %}" truthiness
//     so a literal "0" is dropped;
//   - the play action/poster is-playable/read progress render only when a first
//     chapter exists (mac_url_manga_play(obj,'first') non-empty); the play icon
//     is the shared component_icon img-mode glyph
//     <img class="ts-icon ts-icon--img ts-icon--play media-hero__play-ico"
//     src="<path_tpl>page-builder-components/manga_detail/icons/play.svg">
//     (path_tpl is concatenated directly, exactly as component_icon.twig);
//   - the chapter panel iterates manga_page_list in sid order, using
//     from_name|default(from) as the group label (dropped when falsy) and
//     ep.name|default(nid) as the chapter text, each linking to
//     mac_url_manga_play(obj,{sid,nid}) — the kit default URL is
//     "/manga/{id}/{sid}/{nid}.html" (v11 default manga_chapter url_rule);
//   - the intro panel emits manga_content verbatim (v11 |raw), guarded by
//     Twig truthiness.
//
// Out of scope (integrator / other component tasks). The theme_ads slots
// (icon1/all/banner1) are a separate component; this package emits the
// already-rendered, escaped slot HTML verbatim via Config.Ads. The resolved
// URLs (mac_url_img, mac_url_manga_play, mac_url('manga/index'),
// mac_url_type) and the module label (mac_module_label) are SSR/shared
// concerns, injected through Config/Resolvers with kit defaults. The
// style.css/script.js static assets are catalogued in the component metadata
// but not bundled here. The shared registry already declares manga_detail
// (server/service/builder/pagebuilder kitdata.go componentSchemas and
// scaffoldDefaults); this package does not touch it or any shared registry,
// route, menu or migration, and performs no network/database/cache/filesystem
// access, so it builds and tests in a --network none container with GOPROXY=off.
package mangadetail
