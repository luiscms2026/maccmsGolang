// Package themedesign implements the D06 theme designer state machine slice
// behind the v11 ThemeDesign controller: Load / SaveStep / Publish / History /
// Rollback / Activate for a Page Builder theme (06-builder.md §A5, §C). It
// mirrors app/common/service/themedesign/ThemeDesignService.php.
//
// The design configuration is NOT a database row. It lives in object storage
// under the same templates/{dir} prefix as the template packages, as three
// JSON blobs (TemplatePackageKeys):
//
//	templates/{dir}/draft.json        current editable draft
//	templates/{dir}/published.json    last published design
//	templates/{dir}/history/{ts}.json 17-digit history snapshots
//
// Scope of this slice:
//   - Load: draft, published and factory defaults in one payload.
//   - SaveStep: the STEPS whitelist (ThemeDesignSanitizer::STEPS) with
//     faithful sanitization of the A-segment wizard steps (attributes / navbar
//     / footer / site_chrome / homepage `sections`) plus the self-contained
//     auth_modal step, and the Page Builder branches (page / preset /
//     preset_reset, and homepage with a `page` payload) which consume the
//     pagebuilder package (the PB37 slice: Sanitizer / Scaffolder /
//     MergePbDraftAttributes / ApplyHomepageSeed / BootstrapPbPagesConfig /
//     MergeAuthModal / PresetApplier).
//   - Publish: mode=normal republishes the current dir (idempotent via the
//     Publisher's per-file sha256 check), mode=new clones the source package
//     into a brand-new dir (Cloner) and rejects an existing target dir (409
//     theme_design_dir_exists).
//   - History / Rollback: rollback writes the snapshot back to draft.json only
//     and never touches current.json or published.json — the change takes
//     effect only after the next Publish. History is trimmed to HISTORY_KEEP.
//   - Activate: sets the default site's active template (template.active) and
//     invalidates the default-site page cache.
//
// Out of scope (integrator / later slices), documented rather than faked:
//   - The package materialization side-effects of the preset / preset_reset
//     steps (shell CSS overlay, skeleton rebase) write through the injected
//     PresetApplier port (pagebuilder.PresetApplier + a PackageWriter); when
//     no PresetApplier is injected the draft state is still written and the
//     call fails with ErrPresetApplierNotWired rather than a silent skip. The
//     PB page-artifact compilation (v11 PageBuilderService::publishArtifacts)
//     is not part of this package nor of the pagebuilder slice, so the rebase
//     passes only the design artifacts; the compiled PB pages remain the
//     integrator's wiring.
//   - template.active persistence (v11 ConfigService::update('template', ...))
//     is injected as ActivateStore; the page-cache invalidation is injected as
//     CacheInvalidator (default no-op). Activate without an ActivateStore
//     returns ErrActivateNotWired rather than a fake success.
//
// The package consumes the D16a object-storage contract
// (server/service/builder/templatepkg/storage.ObjectStore) and its
// RebuildPageBuilderTheme / InstallMarketVersion version writer; it must not
// implement S3/RustFS storage primitives itself. Tests run against in-memory
// fixtures with synthetic data only.
package themedesign
