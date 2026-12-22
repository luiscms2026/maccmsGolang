// Package novelhomegrid is the Go rendering component for the v11
// page-builder-kit novel_home_grid list block (PB56).
//
// novel_home_grid renders the "猜你喜欢" novel grid (palette:false,
// palette_inject:true, kind list): a section header (title, optional wordmark,
// subtitle) and a grid of nv-book cards (cover / badge / title / meta).
//
// Scope: this package owns the typed Props (title / title_art / subtitle / num /
// by / exclude_ids + the runtime title_lang / subtitle_lang / section_id
// overrides), the default i18n-key resolution, the card grid render entry,
// Schema/Component metadata and component-level tests. The novel data (mac_art,
// exclude_ids-filtered and capped) and the shared cover-empty / chapter-remarks
// partials are injected through Items and Resolvers; nil seams degrade rather
// than fabricating data.
//
// The exclude_ids filter + fetch_n (num + len(exclude_ids), capped at 48) and
// the by fallback (empty → hits) are data-fetch concerns for the SSR side, not
// the render entry (which renders already-filtered Items).
//
// The component id ("novel_home_grid") and its props schema (by / exclude_ids /
// num / subtitle / title / title_art) already exist in the pagebuilder kitdata
// (knownComponentIDs and componentSchemas). This package does not wire the
// runtime registry, page tree, presets, SSR first-paint, migrations, or shared
// partials — those are the integration owner's (W07) concern.
package novelhomegrid
