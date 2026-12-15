package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// fixedNow is the deterministic install clock for the tests below. The version
// suffix comes from seqRand (00000000, 00000001, ...), so the first version is
// always "20261215203905-00000000" and each subsequent version is distinct.
var fixedNow = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

// seqRand is a deterministic io.Reader yielding the 4-byte big-endian counter
// 00000000, 00000001, ... so consecutive versions never collide, exactly the
// property crypto/rand gives production version numbers.
type seqRand struct{ n uint32 }

func (r *seqRand) Read(p []byte) (int, error) {
	var b [4]byte
	n := r.n
	r.n++
	b[0] = byte(n >> 24)
	b[1] = byte(n >> 16)
	b[2] = byte(n >> 8)
	b[3] = byte(n)
	return copy(p, b[:]), nil
}

// newTestService builds a Service whose version numbers are deterministic.
func newTestService(store ObjectStore) *Service {
	s := New(store)
	s.now = func() time.Time { return fixedNow }
	s.rand = &seqRand{}
	return s
}

// sampleFiles is the fixed package used across the G04 tests.
func sampleFiles() map[string]string {
	return map[string]string{
		"index.twig":    "<h1>hello</h1>",
		"asset/app.css": "body{color:red}",
	}
}

func sampleProvenance() map[string]any {
	return map[string]any{
		"catalog_item_id": "item-1",
		"name":            "My Theme",
		"catalog_version": "1.0.0",
		"admin_id":        7,
		"installed_at":    1730000000,
	}
}

// TestD06 is the domain-06 entry for this slice. It groups the G04 acceptance
// cases under stable sub-test names so `go test -run '^TestD06$'` selects every
// case below instead of silently matching zero tests.
func TestD06(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("install_failure_midwrite_leaves_no_residual_version", testInstallFailureNoResidual)
		t.Run("install_failure_after_commit_still_cleans_written_object", testInstallFailureAfterWriteNoResidual)
		t.Run("same_config_replay_identical_sha256_adds_no_version", testSameConfigReplayNoNewVersion)
		t.Run("manifest_records_per_file_sha256_size_mtime", testManifestRecordsPerFile)
	})
}

// failAfterPutStore simulates the ambiguous object-store failure where the
// server committed the object but the client still received an error. The
// failed key must be part of the best-effort cleanup set so no residual file,
// provenance or manifest object is left behind.
type failAfterPutStore struct {
	*MemoryObjectStore
	failKey string
	err     error
}

func (s *failAfterPutStore) Put(ctx context.Context, key string, content []byte) error {
	if err := s.MemoryObjectStore.Put(ctx, key, content); err != nil {
		return err
	}
	if key == s.failKey {
		return s.err
	}
	return nil
}

// G04 fault injection: fail on a Put that already committed its object. In
// particular a failing manifest write must remove the manifest too (the
// manifest is the installed criterion), and a failing file/provenance write
// must remove that just-written object as well.
func testInstallFailureAfterWriteNoResidual(t *testing.T) {
	const dir = "mydir"
	const version = "20261215203905-00000000"

	cases := []struct {
		name    string
		failKey string
	}{
		{"failing_file_put_after_commit", FileKey(dir, version, "asset/app.css")},
		{"failing_provenance_put_after_commit", ProvenanceKey(dir, version)},
		{"failing_manifest_put_after_commit", ManifestKey(dir, version)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			base := NewMemoryObjectStore()
			store := &failAfterPutStore{
				MemoryObjectStore: base,
				failKey:           tc.failKey,
				err:               errors.New("injected failure after object commit"),
			}
			svc := newTestService(store)

			if _, err := svc.InstallMarketVersion(ctx, dir, sampleFiles(), sampleProvenance()); err == nil {
				t.Fatal("InstallMarketVersion() error = nil, want injected failure")
			}
			for _, key := range base.Keys() {
				if strings.HasPrefix(key, DirPrefix(dir)+"/") {
					t.Fatalf("residual object after failed install: %s", key)
				}
			}
			if ok, err := svc.VersionInstalled(ctx, dir, version); err != nil || ok {
				t.Fatalf("VersionInstalled() = (%v, %v), want (false, nil)", ok, err)
			}
			if v, err := svc.InstalledVersion(ctx, dir); err != nil || v != "" {
				t.Fatalf("InstalledVersion() = (%q, %v), want (\"\", nil)", v, err)
			}
		})
	}
}

// G04: inject an object-store failure mid-write (on the last, manifest, write)
// and assert no residual version remains — no objects under the package prefix,
// VersionInstalled=false and InstalledVersion="" — because the cleanup deleted
// the two file objects and the provenance object already written.
func testInstallFailureNoResidual(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryObjectStore()
	svc := newTestService(store)

	const dir = "mydir"
	const version = "20261215203905-00000000"

	// Fail exactly the manifest Put — the last write. Everything before it
	// (two files + provenance) is written first and must then be rolled back.
	store.BeforePut = func(key string) error {
		if key == ManifestKey(dir, version) {
			return errors.New("injected object-store failure")
		}
		return nil
	}

	if _, err := svc.InstallMarketVersion(ctx, dir, sampleFiles(), sampleProvenance()); err == nil {
		t.Fatal("InstallMarketVersion() error = nil, want injected failure")
	}

	for _, key := range store.Keys() {
		if strings.HasPrefix(key, DirPrefix(dir)+"/") {
			t.Fatalf("residual object after failed install: %s", key)
		}
	}
	if ok, err := svc.VersionInstalled(ctx, dir, version); err != nil || ok {
		t.Fatalf("VersionInstalled() = (%v, %v), want (false, nil)", ok, err)
	}
	if v, err := svc.InstalledVersion(ctx, dir); err != nil || v != "" {
		t.Fatalf("InstalledVersion() = (%q, %v), want (\"\", nil)", v, err)
	}
}

// G04: replay the same config with identical per-file sha256 and assert no new
// version is created (nil result, unchanged object count, unchanged current
// pointer), then a changed file produces a distinct version (counter-example).
func testSameConfigReplayNoNewVersion(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryObjectStore()
	svc := newTestService(store)

	const dir = "mydir"

	v1, err := svc.RebuildPageBuilderTheme(ctx, dir, sampleFiles(), sampleProvenance())
	if err != nil {
		t.Fatalf("first RebuildPageBuilderTheme() error = %v", err)
	}
	if v1 == nil {
		t.Fatal("first RebuildPageBuilderTheme() = nil, want a new version")
	}
	countAfterFirst := store.ObjectCount()

	v2, err := svc.RebuildPageBuilderTheme(ctx, dir, sampleFiles(), sampleProvenance())
	if err != nil {
		t.Fatalf("second RebuildPageBuilderTheme() error = %v", err)
	}
	if v2 != nil {
		t.Fatalf("second RebuildPageBuilderTheme() = %q, want nil (no new version)", *v2)
	}
	if got := store.ObjectCount(); got != countAfterFirst {
		t.Fatalf("object count changed on identical replay: %d -> %d", countAfterFirst, got)
	}
	cur, err := svc.CurrentVersion(ctx, dir)
	if err != nil || cur != *v1 {
		t.Fatalf("CurrentVersion() = (%q, %v), want (%q, nil)", cur, err, *v1)
	}

	changed := sampleFiles()
	changed["index.twig"] = "<h1>hello world</h1>"
	v3, err := svc.RebuildPageBuilderTheme(ctx, dir, changed, sampleProvenance())
	if err != nil {
		t.Fatalf("changed RebuildPageBuilderTheme() error = %v", err)
	}
	if v3 == nil || *v3 == *v1 {
		t.Fatalf("changed RebuildPageBuilderTheme() = %v, want a new distinct version", v3)
	}
}

// G04: the manifest records per-file sha256/size/mtime, the file objects are
// stored under files/{version}/{relpath}, provenance under provenance/{version},
// and install does not write current.json (install/enable separation).
func testManifestRecordsPerFile(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryObjectStore()
	svc := newTestService(store)

	const dir = "mydir"
	files := sampleFiles()
	provenance := sampleProvenance()

	version, err := svc.InstallMarketVersion(ctx, dir, files, provenance)
	if err != nil {
		t.Fatalf("InstallMarketVersion() error = %v", err)
	}
	if version != "20261215203905-00000000" {
		t.Fatalf("version = %q, want %q", version, "20261215203905-00000000")
	}

	// Version-installed criterion: manifest exists.
	if ok, err := svc.VersionInstalled(ctx, dir, version); err != nil || !ok {
		t.Fatalf("VersionInstalled() = (%v, %v), want (true, nil)", ok, err)
	}

	// Manifest content: per-file sha256/size/mtime.
	b, err := store.Get(ctx, ManifestKey(dir, version))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	for relpath, content := range files {
		entry, ok := m[relpath]
		if !ok {
			t.Fatalf("manifest missing relpath %q", relpath)
		}
		sum := sha256.Sum256([]byte(content))
		if entry.Hash != hex.EncodeToString(sum[:]) {
			t.Errorf("manifest[%q].hash = %q, want %q", relpath, entry.Hash, hex.EncodeToString(sum[:]))
		}
		if entry.Size != len(content) {
			t.Errorf("manifest[%q].size = %d, want %d", relpath, entry.Size, len(content))
		}
		if entry.Mtime != fixedNow.Unix() {
			t.Errorf("manifest[%q].mtime = %d, want %d", relpath, entry.Mtime, fixedNow.Unix())
		}
	}

	// File entities land under files/{version}/{relpath} with exact content.
	for relpath, content := range files {
		got, err := store.Get(ctx, FileKey(dir, version, relpath))
		if err != nil {
			t.Fatalf("read file %q: %v", relpath, err)
		}
		if string(got) != content {
			t.Errorf("file %q content = %q, want %q", relpath, got, content)
		}
	}

	// Provenance object exists.
	if _, err := store.Get(ctx, ProvenanceKey(dir, version)); err != nil {
		t.Fatalf("read provenance: %v", err)
	}

	// Install does not write current.json (activation is a separate step).
	if ok, _ := store.Exists(ctx, CurrentKey(dir)); ok {
		t.Fatal("install wrote current.json, want none")
	}

	// Latest installed version resolves to this version.
	if got, err := svc.InstalledVersion(ctx, dir); err != nil || got != version {
		t.Fatalf("InstalledVersion() = (%q, %v), want (%q, nil)", got, err, version)
	}
}
