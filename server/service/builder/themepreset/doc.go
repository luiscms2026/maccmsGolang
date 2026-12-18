// Package themepreset implements the D06 theme-designer "create from preset"
// slice: v11 ThemeDesignService::createFromPreset (POST
// /admin/theme-design/create-from-preset, a new contract with no trace.tsv V
// number yet). It clones the Page Builder scaffold into a brand-new theme
// package and writes it to object storage, without touching the source theme
// currently being edited.
//
// v11 flow (baseDir=null, the only form this slice implements):
//
//	buildDefaults(target) + mergePbDraftAttributes + applyHomepageSeed
//	+ meta{name,intro} + bootstrapPbPagesConfig
//	-> design artifacts (theme-design.json, asset/css/theme-override.css, info.ini)
//	-> PresetApplier::mergeStarterPublishFiles (shared starter kit + shell CSS
//	   + np2 overlay) via pagebuilder.PresetApplier.RebaseChanges
//	-> packageService::publishFromFilesystem (object-storage write) via the
//	   injected themedesign.Cloner
//	-> write draft.json / published.json / history/{ts}.json
//
// The new directory name must match /^[a-z][a-z0-9_-]{1,31}$/ and must not be
// a reserved dir (np2-starter / pb-starter / starter). An existing or invalid
// directory is rejected before anything is written. A clone failure leaves no
// draft (the design blobs are written only after a successful version write),
// and the source package is never modified (CreateFromPreset never reads from
// nor writes to the source dir — the scaffold comes from the embedded starter
// kit, not from a source package).
//
// Scope of this slice:
//   - CreateFromPreset(presetID, newDir, newName, newIntro): validation of the
//     new dir name / reserved dirs / existing dir / empty name, preset
//     normalization, config assembly via the exported pagebuilder helpers
//     (MergePbDraftAttributes / ApplyHomepageSeed / BootstrapPbPagesConfig),
//     scaffold materialisation via pagebuilder.PresetApplier.RebaseChanges,
//     object-storage version write via the themedesign.Cloner port, and the
//     draft/published/history blob writes.
//
// Out of scope (integrator / later slices), documented rather than faked:
//   - The PB page-artifact compilation (v11 PageBuilderService::publishArtifacts)
//     and ensurePublishPageSeeds are not available in the pagebuilder slice, so
//     the cloned package carries the starter kit + design artifacts but no
//     compiled html/<route>.* page artifacts. That is the integrator's wiring
//     (the same boundary themedesign documents for the preset_reset step).
//   - The production themedesign objectStoreCloner is unexported; this package
//     consumes the exported themedesign.Cloner interface. New() wires a
//     storage.Service-backed default cloner (the fresh-scaffold write = the
//     objectStoreCloner.Clone(ctx, "", target, files, provenance) shape) and
//     WithCloner lets the integrator inject the production one.
//   - The gin route / permission point (theme_design.publish) are the HTTP
//     adapter's / integrator's wiring (S50600); this is the service slice only.
//
// The package consumes the D16a object-storage contract
// (server/service/builder/templatepkg/storage.ObjectStore) and its
// InstallMarketVersion / SetCurrent version writer; it must not implement
// S3/RustFS storage primitives itself. Tests run against in-memory fixtures
// with synthetic data only.
package themepreset
