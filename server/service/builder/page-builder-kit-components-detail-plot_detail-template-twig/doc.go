// Package plotdetail implements the Page Builder component "plot_detail"
// (分集剧情阅读器), the Go-native counterpart of the v11 component
// page-builder-kit/components/detail/plot_detail/template.twig plus its
// component.json props schema.
//
// v11 reference (read-only PHP, not executed):
//   - template:     page-builder-kit/components/detail/plot_detail/template.twig
//   - props schema: page-builder-kit/components/detail/plot_detail/component.json
//   - styles:       page-builder-kit/components/detail/plot_detail/style.css
//   - script:       page-builder-kit/components/detail/plot_detail/script.js
//   - cover macro:  page-builder-kit/twig/components.twig (c.lazy_img)
//   - URL bridge:   app/common/twig/PageBuilderMacBridge.php::macUrlPlotDetail
//     → app/common/service/template/v10compat/V10UrlBuilder.php::model
//     (controller=plot, action=detail → /plot/{vod_id} + ?page=N, page 1 omitted).
//   - data source:  app/common/service/template/v10compat/V10PageContext.php:425-427
//     (vod_plot_list is keyed by 1-based page, each entry {name, detail}).
//
// Scope. This package owns exactly one component (组件不等于整站): the typed
// props schema (Props/Schema, component.json "props" — empty for plot_detail),
// the component.json-equivalent metadata (Component()), and the Go
// html/template render entrypoint (Render) reproducing the v11 markup: the
// <div class="pb-plot-detail" data-component="plot_detail"> wrapper with a
// media panel (lazy cover + current-episode title/body + prev/next nav) and,
// when plots exist, the episode picker panel (选集).
//
// Faithful to the v11 template:
//   - the current episode is plots[page] falling back to plots[1] when the
//     requested page key is absent, and to an empty entry when the list is
//     empty (template.twig lines 2-5: `plots[page]|default(plots[1]|default({}))`);
//   - param.page < 1 clamps to 1 (template.twig line 4);
//   - an empty cur.name renders the <span data-lang="plot_cur_episode_default">
//     本集剧情</span> fallback, an empty cur.detail renders the
//     <p data-lang="plot_no_summary">本集暂无剧情简介</p> fallback;
//   - the prev/next buttons appear only when plots[page-1] / plots[page+1] are
//     defined keys (Twig `is defined`, not truthiness), matching the v11 data
//     shape whose keys are 1..N so page 1 never has a prev and page N never a
//     next;
//   - the episode list iterates keys in ascending order, marks the current
//     page with class "is-active", and falls back to the page number as the
//     link text when ep.name is empty (`ep.name|default(k)`);
//   - the cover uses the shared lazy_img macro: <img class=""
//     data-original="<mac_url_img(vod_pic)>" src="<mac_lazy_placeholder()>"
//     alt="<vod_name>">.
//
// Out of scope (integrator / other component tasks). The resolved image URL
// (mac_url_img), the lazy placeholder (mac_lazy_placeholder) and the per-page
// plot URL (mac_url_plot_detail → /plot/{vod_id}?page=N) are SSR/theme layer
// concerns; Render receives them through Config (ImgURL / LazyPlaceholder /
// PlotURL, with kit defaults). The style.css/script.js static assets are
// catalogued in the component.json metadata but not bundled here. The shared
// component registry already declares plot_detail with an empty props schema
// (server/service/builder/pagebuilder/kitdata.go componentSchemas); this
// package does not touch it or any shared registry, route, menu or migration,
// and performs no network/database/cache/filesystem access, so it builds and
// tests in a --network none container with GOPROXY=off.
package plotdetail
