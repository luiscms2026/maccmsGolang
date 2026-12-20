package pluginpruneversions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// testNow is a fixed wall clock so version strings and grace windows are
// deterministic across the suite. It is built in time.Local so versionAt
// strings (parsed in time.Local by versionTimestamp) compare against the same
// absolute instants regardless of host timezone.
func testNow() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local) }

// versionAt returns the 14-digit version string for testNow shifted by seconds.
func versionAt(delta time.Duration) string {
	return testNow().Add(delta).Format("20060102150405")
}

// keepVal builds a KeepSource returning a fixed valid value.
func keepVal(v int) KeepSource { return func() (int, bool) { return v, true } }

// keepInvalid builds a KeepSource that reports "no valid value" (→ DefaultKeep).
func keepInvalid() KeepSource { return func() (int, bool) { return 0, false } }

// newPruner wires a memory store + version source with a fixed clock.
func newPruner(keep KeepSource) (*MemoryObjectStore, *MemoryVersionSource, *Pruner) {
	store := NewMemoryObjectStore()
	versions := NewMemoryVersionSource()
	p := New(store, versions, keep, WithNow(testNow))
	return store, versions, p
}

// seedVersion writes a complete market version: manifest + one file + provenance.
func seedVersion(store *MemoryObjectStore, slug, version string) {
	store.WriteFile(manifestKey(slug, version))
	store.WriteFile(fileDirKey(slug, version) + "V" + version + "/Entry.php")
	store.WriteFile(provenanceKey(slug, version))
}

// seedManifestOnly writes only a manifest (used to vary keep sets cheaply).
func seedManifestOnly(store *MemoryObjectStore, slug, version string) {
	store.WriteFile(manifestKey(slug, version))
}

// seedOrphan writes only a file under files/{version}/ (no manifest).
func seedOrphan(store *MemoryObjectStore, slug, version string) {
	store.WriteFile(fileDirKey(slug, version) + "V" + version + "/Entry.php")
}

// manifests returns the manifest versions present for slug, newest-first.
func manifests(store *MemoryObjectStore, slug string) []string {
	var out []string
	prefix := dirPrefix(slug) + "/manifest/"
	for key := range store.files {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		name := key[len(prefix):]
		if len(name) > 5 && name[len(name)-5:] == ".json" {
			out = append(out, name[:len(name)-5])
		}
	}
	sortStringsDesc(out)
	return out
}

func sortStringsDesc(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] > s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func ctx() context.Context { return context.Background() }

// seedVersions seeds count versions 20261001000001..NN and returns them
// ascending.
func seedVersions(store *MemoryObjectStore, slug string, count int) []string {
	versions := make([]string, count)
	for i := 0; i < count; i++ {
		v := "2026100100000" + string(rune('1'+i))
		versions[i] = v
		seedVersion(store, slug, v)
	}
	return versions
}

// sixVersions seeds 6 versions and returns them ascending.
func sixVersions(store *MemoryObjectStore, slug string) []string {
	return seedVersions(store, slug, 6)
}

func TestKeepNewestPlusCurrent(t *testing.T) {
	store, versions, p := newPruner(keepVal(3))
	slug := "demo_a"
	v := sixVersions(store, slug)
	// current points at v[1] (the 5th-newest); it must survive regardless.
	versions.Set(slug, v[1])

	r := p.PruneSlug(ctx(), slug)
	if r.DeletedVersions != 2 || r.DeletedOrphans != 0 || r.Failures != 0 {
		t.Fatalf("PruneSlug = %+v, want deleted_versions=2 deleted_orphans=0 failures=0", r)
	}
	got := manifests(store, slug)
	want := []string{v[5], v[4], v[3], v[1]}
	if !equalStrings(got, want) {
		t.Fatalf("manifests = %v, want %v", got, want)
	}
	// deleted versions' manifest/files/provenance are all gone.
	for _, gone := range []string{v[0], v[2]} {
		if store.Has(manifestKey(slug, gone)) || store.Has(provenanceKey(slug, gone)) || store.Has(fileDirKey(slug, gone)+"V"+gone+"/Entry.php") {
			t.Fatalf("version %s not fully reclaimed", gone)
		}
	}
}

func TestCurrentAlwaysKeptEvenOldest(t *testing.T) {
	store, versions, p := newPruner(keepVal(3))
	slug := "demo_b"
	v := sixVersions(store, slug)
	// current is the OLDEST version; it must still be protected.
	versions.Set(slug, v[0])

	p.PruneSlug(ctx(), slug)
	got := manifests(store, slug)
	want := []string{v[5], v[4], v[3], v[0]}
	if !equalStrings(got, want) {
		t.Fatalf("manifests = %v, want %v", got, want)
	}
}

func TestCurrentInvalidPointerNotKept(t *testing.T) {
	store, versions, p := newPruner(keepVal(3))
	slug := "demo_badcur"
	v := sixVersions(store, slug)
	// An invalid (non-14-digit) pointer contributes nothing to the keep set
	// (v11 currentVersion returns null), so only the newest 3 survive.
	versions.Set(slug, "not-a-version")

	r := p.PruneSlug(ctx(), slug)
	if r.DeletedVersions != 3 || r.Failures != 0 {
		t.Fatalf("PruneSlug = %+v, want deleted_versions=3 failures=0", r)
	}
	got := manifests(store, slug)
	want := []string{v[5], v[4], v[3]}
	if !equalStrings(got, want) {
		t.Fatalf("manifests = %v, want %v", got, want)
	}
}

func TestKeepClamp(t *testing.T) {
	cases := []struct {
		name string
		keep KeepSource
		want int // remaining manifest count after pruning 12 versions
	}{
		{"zero", keepVal(0), 3},
		{"negative", keepVal(-5), 3},
		{"two", keepVal(2), 3},
		{"huge", keepVal(1000), 12}, // 100 > 12, so all kept
		{"non_integer", keepInvalid(), 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, _, p := newPruner(tc.keep)
			slug := "clamp"
			for i := 1; i <= 12; i++ {
				seedManifestOnly(store, slug, "202610010000"+pad2(i))
			}
			p.PruneSlug(ctx(), slug)
			if got := len(manifests(store, slug)); got != tc.want {
				t.Fatalf("remaining = %d, want %d", got, tc.want)
			}
		})
	}
}

func pad2(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

func TestKeepClampUpperBound100(t *testing.T) {
	store, _, p := newPruner(keepVal(1000))
	slug := "upper"
	for i := 1; i <= 105; i++ {
		seedManifestOnly(store, slug, "20261001000"+pad3(i))
	}
	r := p.PruneSlug(ctx(), slug)
	if r.DeletedVersions != 5 {
		t.Fatalf("deleted_versions = %d, want 5", r.DeletedVersions)
	}
	if got := len(manifests(store, slug)); got != 100 {
		t.Fatalf("remaining = %d, want 100", got)
	}
	if !store.Has(manifestKey(slug, "20261001000006")) {
		t.Fatalf("oldest kept version missing")
	}
}

func pad3(n int) string {
	if n < 10 {
		return "00" + string(rune('0'+n))
	}
	if n < 100 {
		return "0" + string(rune('0'+n/10)) + string(rune('0'+n%10))
	}
	return string(rune('0'+n/100)) + string(rune('0'+(n/10)%10)) + string(rune('0'+n%10))
}

func TestDeleteOrderManifestThenFiles(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_c"
	v := seedVersions(store, slug, 5)

	// Directory deletes fail: manifest is deleted first (version un-rollbackable),
	// files survive and are re-collected as orphans on the next pass.
	store.SetFailDeleteDirectory(errors.New("files delete interrupted"))

	first := p.PruneSlug(ctx(), slug)
	if first.Failures != 4 || first.DeletedVersions != 0 {
		t.Fatalf("first = %+v, want failures=4 deleted_versions=0", first)
	}
	// manifests for the two reclaimed versions are gone, files survive.
	if store.Has(manifestKey(slug, v[0])) {
		t.Fatalf("v0 manifest should have been deleted")
	}
	if store.Has(manifestKey(slug, v[1])) {
		t.Fatalf("v1 manifest should have been deleted")
	}
	if !store.Has(fileDirKey(slug, v[0])+"V"+v[0]+"/Entry.php") || !store.Has(fileDirKey(slug, v[1])+"V"+v[1]+"/Entry.php") {
		t.Fatalf("v0/v1 files should have survived the directory-delete failure")
	}

	// Second pass (no injected failure) reaps the two orphaned files dirs.
	store.SetFailDeleteDirectory(nil)
	second := p.PruneSlug(ctx(), slug)
	if second.Failures != 0 || second.DeletedVersions != 0 || second.DeletedOrphans != 2 {
		t.Fatalf("second = %+v, want failures=0 deleted_versions=0 deleted_orphans=2", second)
	}
	if store.Has(fileDirKey(slug, v[0])+"V"+v[0]+"/Entry.php") || store.Has(fileDirKey(slug, v[1])+"V"+v[1]+"/Entry.php") {
		t.Fatalf("orphan files should be reaped on the second pass")
	}
}

func TestSingleVersionDeleteFailureIsolates(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_d"
	v := sixVersions(store, slug)

	// Only v[1]'s manifest delete fails; v0/v2 still get reclaimed.
	store.SetFailDeleteFile(manifestKey(slug, v[1]), errors.New("delete failed"))

	r := p.PruneSlug(ctx(), slug)
	if r.DeletedVersions != 2 || r.DeletedOrphans != 0 || r.Failures != 1 {
		t.Fatalf("PruneSlug = %+v, want deleted_versions=2 deleted_orphans=0 failures=1", r)
	}
	// v1 stays fully intact (manifest + files), v0/v2 fully reclaimed.
	if !store.Has(manifestKey(slug, v[1])) || !store.Has(fileDirKey(slug, v[1])+"V"+v[1]+"/Entry.php") {
		t.Fatalf("v1 should stay intact")
	}
	if store.Has(manifestKey(slug, v[0])) || store.Has(manifestKey(slug, v[2])) {
		t.Fatalf("v0/v2 manifests should be reclaimed")
	}
	if got := manifests(store, slug); !equalStrings(got, []string{v[5], v[4], v[3], v[1]}) {
		t.Fatalf("manifests = %v", got)
	}
}

func TestOrphanGrace(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_e"
	old := versionAt(-2 * time.Hour)
	recent := versionAt(-10 * time.Minute)
	future := versionAt(time.Hour)
	seedOrphan(store, slug, old)
	seedOrphan(store, slug, recent)
	seedOrphan(store, slug, future)

	r := p.PruneSlug(ctx(), slug)
	if r.DeletedVersions != 0 || r.DeletedOrphans != 1 || r.Failures != 0 {
		t.Fatalf("PruneSlug = %+v, want deleted_versions=0 deleted_orphans=1 failures=0", r)
	}
	if store.Has(fileDirKey(slug, old) + "V" + old + "/Entry.php") {
		t.Fatalf("old orphan should be deleted")
	}
	if !store.Has(fileDirKey(slug, recent)+"V"+recent+"/Entry.php") || !store.Has(fileDirKey(slug, future)+"V"+future+"/Entry.php") {
		t.Fatalf("recent/future orphans should be kept")
	}
}

func TestOrphanGraceBoundary(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_f"
	inside := versionAt(-3590 * time.Second)  // still within one hour
	outside := versionAt(-3700 * time.Second) // past the grace window
	seedOrphan(store, slug, inside)
	seedOrphan(store, slug, outside)

	p.PruneSlug(ctx(), slug)
	if !store.Has(fileDirKey(slug, inside) + "V" + inside + "/Entry.php") {
		t.Fatalf("inside-boundary orphan should be kept")
	}
	if store.Has(fileDirKey(slug, outside) + "V" + outside + "/Entry.php") {
		t.Fatalf("outside-boundary orphan should be deleted")
	}
}

func TestUnparseableVersionNeverSwept(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_g"
	// 14 digits but not a valid date (month 99); must never be treated as old.
	bad := "99999999999999"
	seedOrphan(store, slug, bad)

	r := p.PruneSlug(ctx(), slug)
	if r.DeletedOrphans != 0 || r.Failures != 0 {
		t.Fatalf("PruneSlug = %+v, want no orphan deletion", r)
	}
	if !store.Has(fileDirKey(slug, bad) + "V" + bad + "/Entry.php") {
		t.Fatalf("unparseable version should be left untouched")
	}
}

func TestInFlightUploadUntouched(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_h"
	v := versionAt(-30 * time.Second)
	seedOrphan(store, slug, v)

	p.PruneSlug(ctx(), slug)
	if !store.Has(fileDirKey(slug, v) + "V" + v + "/Entry.php") {
		t.Fatalf("in-flight upload should not be swept")
	}
}

func TestPruneAllSkipsInvalidSlug(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	a, b := "demo_i", "demo_j"
	va, vb := seedVersions(store, a, 5), seedVersions(store, b, 5)
	store.WriteFile("plugins/Bad-Slug/manifest/20261001000001.json")

	total, err := p.PruneAll(ctx())
	if err != nil {
		t.Fatalf("PruneAll error = %v", err)
	}
	if total.Slugs != 2 || total.DeletedVersions != 4 || total.Failures != 0 {
		t.Fatalf("PruneAll = %+v, want slugs=2 deleted_versions=4 failures=0", total)
	}
	if got := manifests(store, a); !equalStrings(got, []string{va[4], va[3], va[2]}) {
		t.Fatalf("a manifests = %v", got)
	}
	if got := manifests(store, b); !equalStrings(got, []string{vb[4], vb[3], vb[2]}) {
		t.Fatalf("b manifests = %v", got)
	}
	if !store.Has("plugins/Bad-Slug/manifest/20261001000001.json") {
		t.Fatalf("invalid-slug directory should be left untouched")
	}
}

func TestPruneAllListFailureIsHardError(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	store.SetFailList(errors.New("bucket list down"))
	if _, err := p.PruneAll(ctx()); err == nil {
		t.Fatalf("PruneAll should fail closed when the slug listing fails")
	}
}

func TestCurrentVersionReadFailureFailsClosed(t *testing.T) {
	store, versions, p := newPruner(keepVal(3))
	slug := "demo_k"
	sixVersions(store, slug)
	versions.SetFail(errVersionSourceDown)

	r := p.PruneSlug(ctx(), slug)
	if r.Failures != 1 || r.DeletedVersions != 0 || r.DeletedOrphans != 0 {
		t.Fatalf("PruneSlug = %+v, want failures=1 and no deletion (fail-closed)", r)
	}
	if got := manifests(store, slug); len(got) != 6 {
		t.Fatalf("all versions should be preserved on a version-source failure, got %d", len(got))
	}
}

func TestManifestListFailureCountsFailure(t *testing.T) {
	store, _, p := newPruner(keepVal(3))
	slug := "demo_l"
	sixVersions(store, slug)
	// SetFailList affects every List; PruneSlug's first List is manifestVersions,
	// so the manifest listing failure is counted and nothing is deleted.
	store.SetFailList(errors.New("manifest list down"))
	r := p.PruneSlug(ctx(), slug)
	if r.Failures != 1 || r.DeletedVersions != 0 {
		t.Fatalf("PruneSlug = %+v, want failures=1 deleted_versions=0", r)
	}
}

func TestInvalidSlugNoop(t *testing.T) {
	_, _, p := newPruner(keepVal(3))
	r := p.PruneSlug(ctx(), "Bad-Slug")
	if r != (SlugResult{}) {
		t.Fatalf("invalid slug = %+v, want zero result", r)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
