package pluginpruneversions

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/market"
)

// Pruner implements the D07 plugin:prune-versions command body (v11
// PluginVersionPruner).
type Pruner struct {
	objects  ObjectStore
	versions VersionSource
	keep     KeepSource
	now      func() time.Time // wall clock driving the orphan grace window
}

// Option configures a Pruner.
type Option func(*Pruner)

// WithNow injects the clock used for the orphan grace window (default:
// time.Now).
func WithNow(fn func() time.Time) Option {
	return func(p *Pruner) { p.now = fn }
}

// New returns a Pruner backed by objects, versions and keep. keep defaults to
// "no valid value" (→ DefaultKeep) when nil; now defaults to time.Now.
func New(objects ObjectStore, versions VersionSource, keep KeepSource, opts ...Option) *Pruner {
	p := &Pruner{
		objects:  objects,
		versions: versions,
		keep:     keep,
		now:      time.Now,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Summary renders the pass as the v11 command output line (without the console
// <info> tags). It is provided so the command layer can present the same text
// v11 prints.
func (p *Pruner) Summary(s Summary) string {
	return fmt.Sprintf("已处理 %d 个插件，回收 %d 个历史版本、%d 个孤儿文件目录，失败 %d 项",
		s.Slugs, s.DeletedVersions, s.DeletedOrphans, s.Failures)
}

// PruneAll reclaims every market plugin slug's history (v11 pruneAll). It
// returns a hard error only when the top-level slug listing fails — a failure
// that means nothing could be enumerated, so the command must not report
// success. Per-slug failures accumulate in Summary.Failures and the command
// layer maps Failures > 0 to a non-zero exit code.
func (p *Pruner) PruneAll(ctx context.Context) (Summary, error) {
	slugs, err := p.listSlugs(ctx)
	if err != nil {
		return Summary{}, err
	}
	total := Summary{}
	for _, slug := range slugs {
		r := p.PruneSlug(ctx, slug)
		total.Slugs++
		total.DeletedVersions += r.DeletedVersions
		total.DeletedOrphans += r.DeletedOrphans
		total.Failures += r.Failures
	}
	return total, nil
}

// PruneSlug reclaims one market plugin slug's history (v11 pruneSlug). It never
// returns an error: individual failures are counted in SlugResult.Failures so
// one broken version or a failed listing never aborts the rest of the pass. An
// invalid slug is a no-op result.
func (p *Pruner) PruneSlug(ctx context.Context, slug string) SlugResult {
	r := SlugResult{}
	if !market.ValidSlug(slug) {
		return r
	}

	versions, err := p.manifestVersions(ctx, slug)
	if err != nil {
		r.Failures++
		return r
	}

	// newest-first (v11 rsort over same-length 14-digit strings).
	sort.Slice(versions, func(i, j int) bool { return versions[i] > versions[j] })

	keep := p.keepSet(versions)

	// current version pointer: always retained, never counted against N.
	// A read failure is fail-closed — the keep set cannot be completed safely,
	// so the slug is skipped and the failure is counted (see package doc).
	current, err := p.versions.CurrentVersion(ctx, slug)
	if err != nil {
		r.Failures++
		return r
	}
	// v11 currentVersion() keeps the pointer only when it is a valid 14-digit
	// version; an absent or malformed pointer contributes nothing to the keep
	// set.
	if current != "" && market.ValidVersion(current) {
		keep = append(keep, current)
	}

	deleted := make([]string, 0, len(versions))
	for _, v := range versions {
		if contains(keep, v) {
			continue
		}
		// Single try block, v11 order: manifest → files/ → provenance. The
		// version is recorded as manifest-deleted before the files delete, so a
		// files-delete failure leaves it recoverable as an orphan next pass.
		ok := true
		if err := p.objects.DeleteFile(ctx, manifestKey(slug, v)); err != nil {
			ok = false
		} else {
			deleted = append(deleted, v)
		}
		if ok {
			if err := p.objects.DeleteDirectory(ctx, fileDirKey(slug, v)); err != nil {
				ok = false
			}
		}
		if ok {
			if err := p.objects.DeleteFile(ctx, provenanceKey(slug, v)); err != nil {
				ok = false
			}
		}
		if ok {
			r.DeletedVersions++
		} else {
			r.Failures++
		}
	}

	// Orphan cleanup: files/{version}/ without a manifest, older than the grace
	// window. Versions whose manifest was just deleted above (and whose files
	// survived) are re-tried here.
	files, err := p.filesVersions(ctx, slug)
	if err != nil {
		r.Failures++
		return r
	}
	withManifest := difference(versions, deleted)
	for _, v := range files {
		if contains(withManifest, v) || versionTimestamp(v) >= p.now().Unix()-OrphanGraceSeconds {
			continue
		}
		if err := p.objects.DeleteDirectory(ctx, fileDirKey(slug, v)); err != nil {
			r.Failures++
			continue
		}
		if !contains(deleted, v) {
			r.DeletedOrphans++
		}
	}

	return r
}

// keepSet returns the newest storageKeepVersions() version strings (v11
// array_slice after rsort).
func (p *Pruner) keepSet(versions []string) []string {
	n := p.storageKeepVersions()
	if n > len(versions) {
		n = len(versions)
	}
	return append([]string(nil), versions[:n]...)
}

// storageKeepVersions clamps the configured keep count to [MinKeep, MaxKeep]
// and falls back to DefaultKeep when the value is absent/invalid/unreadable
// (v11 storageKeepVersions).
func (p *Pruner) storageKeepVersions() int {
	v, ok := p.keep.Keep()
	if !ok {
		return DefaultKeep
	}
	if v < MinKeep {
		return MinKeep
	}
	if v > MaxKeep {
		return MaxKeep
	}
	return v
}

// listSlugs returns the valid market plugin slugs present under the top
// prefix, sorted (v11 slugs()).
func (p *Pruner) listSlugs(ctx context.Context) ([]string, error) {
	entries, err := p.objects.List(ctx, topPrefix+"/")
	if err != nil {
		return nil, err
	}
	slugs := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			continue
		}
		name := strings.TrimPrefix(e.Key, topPrefix+"/")
		if name == e.Key || name == "" {
			continue // not actually under the prefix
		}
		if market.ValidSlug(name) {
			slugs = append(slugs, name)
		}
	}
	sort.Strings(slugs)
	return slugs, nil
}

// manifestVersions returns the valid versions with a manifest file, in list
// order (v11 manifestVersions); the caller re-sorts newest-first.
func (p *Pruner) manifestVersions(ctx context.Context, slug string) ([]string, error) {
	entries, err := p.objects.List(ctx, dirPrefix(slug)+"/manifest/")
	if err != nil {
		return nil, err
	}
	prefix := dirPrefix(slug) + "/manifest/"
	versions := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		name := strings.TrimPrefix(e.Key, prefix)
		if name == e.Key || !strings.HasSuffix(name, ".json") {
			continue
		}
		v := strings.TrimSuffix(name, ".json")
		if market.ValidVersion(v) {
			versions = append(versions, v)
		}
	}
	return versions, nil
}

// filesVersions returns the valid version directories present under files/,
// in list order (v11 filesVersions).
func (p *Pruner) filesVersions(ctx context.Context, slug string) ([]string, error) {
	entries, err := p.objects.List(ctx, dirPrefix(slug)+"/files/")
	if err != nil {
		return nil, err
	}
	prefix := dirPrefix(slug) + "/files/"
	versions := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			continue
		}
		name := strings.TrimPrefix(e.Key, prefix)
		if name == e.Key || name == "" {
			continue
		}
		if market.ValidVersion(name) {
			versions = append(versions, name)
		}
	}
	return versions, nil
}

// contains reports whether s is in list (small lists; linear is fine and
// matches v11 in_array).
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// difference returns the strings in a not present in b (v11 array_diff).
func difference(a, b []string) []string {
	out := make([]string, 0, len(a))
	for _, v := range a {
		if !contains(b, v) {
			out = append(out, v)
		}
	}
	return out
}
