package pagebuilder

import (
	"embed"
	"io/fs"
	"strings"
	"sync"
)

// Embedded Page Builder kit assets, read-only data copied verbatim from the
// v11 page-builder-kit/presets tree:
//
//   - presets/_shared/<route>.json     single-page route seeds (PageScaffolder)
//   - presets/_shared/pb-shell-base.css and presets/<id>/pb-shell.css (shell CSS)
//   - presets/_shared/starter/**        shared starter kit files (rebase)
//   - presets/preset-np2/starter/**     np2 starter overlay files (rebase)
//
// The homepage seeds (seeds.go) stay as raw string constants because they
// contain no backticks; the starter twig/css files do, so they are embedded as
// real files to avoid any escaping hazard. This data is never written back to
// disk, never executed and carries no credentials.
//
//go:embed all:assets
var assetFS embed.FS

const (
	sharedSeedPrefix = "assets/presets/_shared/"
	presetsDirPrefix = "assets/presets/"
	starterDir       = "assets/presets/_shared/starter"
	np2StarterDir    = "assets/presets/preset-np2/starter"
)

func readAsset(path string) (string, bool) {
	b, err := assetFS.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// routeSeedRaw returns the embedded single-page seed JSON for a route slug
// (route with "/" replaced by "-"), or "" when absent.
func routeSeedRaw(slug string) (string, bool) {
	return readAsset(sharedSeedPrefix + slug + ".json")
}

// pbShellBase returns the embedded base pb-shell CSS.
func pbShellBase() (string, bool) {
	return readAsset(sharedSeedPrefix + "pb-shell-base.css")
}

// pbShellPresetCss returns the embedded per-preset pb-shell CSS.
func pbShellPresetCss(presetID string) (string, bool) {
	return readAsset(presetsDirPrefix + presetID + "/pb-shell.css")
}

var (
	starterTreeOnce sync.Once
	starterTree     map[string]string
	np2TreeOnce     sync.Once
	np2Tree         map[string]string
)

// starterTreeFiles mirrors v11 PageBuilderPresetApplier::readStarterTreeFiles:
// every file under presets/_shared/starter (excluding info.ini and dotfiles),
// mapped relpath => content. The returned map is a fresh copy (the string
// values are immutable and shared).
func starterTreeFiles() map[string]string {
	starterTreeOnce.Do(func() {
		starterTree = walkAssetDir(starterDir)
	})
	return cloneStringMap(starterTree)
}

// np2StarterOverlayFiles mirrors v11
// PageBuilderPresetApplier::collectNp2StarterOverlayFiles: every file under
// presets/preset-np2/starter, mapped relpath => content. info.ini is never
// consumed downstream (rebasePackageToSkeleton always unsets it and the
// deletion loop skips it), so it is excluded like the shared starter tree.
func np2StarterOverlayFiles() map[string]string {
	np2TreeOnce.Do(func() {
		np2Tree = walkAssetDir(np2StarterDir)
	})
	return cloneStringMap(np2Tree)
}

func walkAssetDir(dir string) map[string]string {
	out := map[string]string{}
	_ = fs.WalkDir(assetFS, dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(path, dir), "/")
		base := rel
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		if base == "info.ini" || strings.HasPrefix(base, ".") {
			return nil
		}
		if b, err := assetFS.ReadFile(path); err == nil {
			out[rel] = string(b)
		}
		return nil
	})
	return out
}

func cloneStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
