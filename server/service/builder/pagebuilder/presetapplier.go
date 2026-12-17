package pagebuilder

import (
	"context"
	"errors"
)

// PackageWriter is the seam where themedesign / the D16a object-storage
// adapter plugs in. It mirrors the v11 TemplatePackageService::publishFiles
// contract that PageBuilderPresetApplier consumes: write the overlay files
// into dir (same-name overwrite); a nil content deletes that relpath. This
// package defines and consumes the contract and never implements object
// storage itself (that is D16a's job) — the same pattern as
// templatepkg/storage.ObjectStore.
type PackageWriter interface {
	// PublishFiles writes files (relpath => content) into dir. A nil *string
	// value deletes the relpath (mirrors v11 array<string, string|null>).
	PublishFiles(ctx context.Context, dir string, files map[string]*string) error
}

// ErrStarterKitMissing mirrors v11 PageBuilderPresetApplier's RuntimeException
// when the PB starter kit cannot be found. The kit is embedded, so this only
// surfaces if the embed data is corrupted/absent.
var ErrStarterKitMissing = errors.New("pagebuilder: PB starter kit missing")

// fixedPlayerTemplates mirrors v11 FIXED_PLAYER_TEMPLATES: the non-visual
// player/password-gate templates a legacy PB theme may lack and that publish
// must backfill (without overwriting a site-edited file of the same name).
var fixedPlayerTemplates = []string{
	"html/vod/player.twig",
	"html/vod/player_pwd.twig",
	"html/vod/downer.twig",
	"html/vod/downer_pwd.twig",
}

// PresetApplier ports v11 PageBuilderPresetApplier: the package write-back for
// SaveStep's `preset` / `preset_reset` branches. The zero value is not usable —
// construct via NewPresetApplier with a PackageWriter.
type PresetApplier struct {
	packages PackageWriter
}

// NewPresetApplier returns a PresetApplier that writes through packages.
func NewPresetApplier(packages PackageWriter) *PresetApplier {
	return &PresetApplier{packages: packages}
}

// ApplyShellToPackage mirrors v11 applyShellToPackage: write the preset's shell
// CSS overlay into dir. It reports whether the overlay was written (false when
// there is no shell CSS for the preset, no writer is wired, or the write fails).
func (a *PresetApplier) ApplyShellToPackage(ctx context.Context, dir, presetID string) bool {
	files := a.collectPresetOverlayFiles(presetID)
	if len(files) == 0 {
		return false
	}
	if a.packages == nil {
		return false
	}
	return a.packages.PublishFiles(ctx, dir, ptrStringMap(files)) == nil
}

// RebasePackageToSkeleton mirrors v11 rebasePackageToSkeleton: recompute the
// target package's overlay from the shared starter kit + the preset shell CSS +
// the np2 overlay (when preset-np2) + the caller's PB artifact files, deleting
// any np2-starter file that the new preset does not provide. info.ini is never
// overwritten (it is the site's own theme name/description).
func (a *PresetApplier) RebasePackageToSkeleton(ctx context.Context, targetDir, presetID string, pbArtifactFiles map[string]string) error {
	starter := starterTreeFiles()
	if len(starter) == 0 {
		return ErrStarterKitMissing
	}

	changes := a.RebaseChanges(presetID, pbArtifactFiles)
	if len(changes) == 0 {
		return nil
	}
	if a.packages == nil {
		return errors.New("pagebuilder: no package writer wired")
	}
	return a.packages.PublishFiles(ctx, targetDir, changes)
}

// RebaseChanges computes the pure rebase change set (relpath => content, nil
// content = delete) without performing I/O: shared starter kit + preset overlay
// (shell CSS + np2 overlay) + pbArtifactFiles, with info.ini removed and every
// np2-starter file absent from the result marked for deletion. Exported so the
// merge/deletion semantics can be tested with no writer wired.
func (a *PresetApplier) RebaseChanges(presetID string, pbArtifactFiles map[string]string) map[string]*string {
	starter := starterTreeFiles()
	if len(starter) == 0 {
		return nil
	}

	files := mergeStringMaps(starter, a.MergeStarterPublishFiles(presetID, pbArtifactFiles))
	delete(files, "info.ini")
	if len(files) == 0 {
		return nil
	}

	changes := ptrStringMap(files)
	for rel := range np2StarterOverlayFiles() {
		if _, present := changes[rel]; !present && rel != "info.ini" {
			changes[rel] = nil
		}
	}
	return changes
}

// MergeStarterPublishFiles mirrors v11 mergeStarterPublishFiles: the overlay to
// write before object storage — shell CSS (lowest) + np2 starter overlay (when
// preset-np2) + the caller's PB artifact files (highest precedence).
func (a *PresetApplier) MergeStarterPublishFiles(presetID string, files map[string]string) map[string]string {
	presetID = NormalizePresetID(presetID)
	merged := map[string]string{}
	for k, v := range a.collectPresetOverlayFiles(presetID) {
		merged[k] = v
	}
	if presetID == "preset-np2" {
		for k, v := range np2StarterOverlayFiles() {
			merged[k] = v
		}
	}
	for k, v := range files {
		merged[k] = v
	}
	return merged
}

// CollectNp2StarterOverlayFiles mirrors v11 collectNp2StarterOverlayFiles: the
// preset-np2 kit starter overlay (relpath => content), a fresh map.
func (a *PresetApplier) CollectNp2StarterOverlayFiles() map[string]string {
	return np2StarterOverlayFiles()
}

// MissingFixedPlayerTemplates mirrors v11 missingFixedPlayerTemplates: the
// fixed player/password-gate templates that are absent from existingFiles,
// filled from the shared starter kit (never overwriting a site-edited file).
func (a *PresetApplier) MissingFixedPlayerTemplates(existingFiles []string) map[string]string {
	starter := starterTreeFiles()
	if len(starter) == 0 {
		return map[string]string{}
	}
	existing := make(map[string]bool, len(existingFiles))
	for _, f := range existingFiles {
		existing[f] = true
	}
	out := map[string]string{}
	for _, rel := range fixedPlayerTemplates {
		if existing[rel] {
			continue
		}
		if content, ok := starter[rel]; ok {
			out[rel] = content
		}
	}
	return out
}

// collectPresetOverlayFiles mirrors v11 collectPresetOverlayFiles: the shell
// CSS overlay for a preset (asset/css/pb-shell.css), when it exists.
func (a *PresetApplier) collectPresetOverlayFiles(presetID string) map[string]string {
	files := map[string]string{}
	if css, ok := MergeShellCssContent(NormalizePresetID(presetID)); ok {
		files["asset/css/pb-shell.css"] = css
	}
	return files
}

// mergeStringMaps merges overlay into base (overlay wins), returning a fresh map.
func mergeStringMaps(base, overlay map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overlay))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		out[k] = v
	}
	return out
}

// ptrStringMap converts relpath => content to relpath => *string (non-nil
// pointers), the PackageWriter shape for overwrites.
func ptrStringMap(files map[string]string) map[string]*string {
	out := make(map[string]*string, len(files))
	for k, v := range files {
		vv := v
		out[k] = &vv
	}
	return out
}
