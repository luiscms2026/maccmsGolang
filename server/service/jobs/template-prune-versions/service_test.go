package templatepruneversions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

const testDir = "s97pack"

var fixedNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// seedVersion builds a deterministic version `20261001NNNNNN-8-hex`, mirroring
// v11 s97Version($n).
func seedVersion(n int) string {
	return fmt.Sprintf("20261001%06d-%08x", n, n)
}

// versionAt builds a version whose YmdHis prefix is t, mirroring v11
// s97Version($n, $timestamp).
func versionAt(t time.Time, n int) string {
	return t.Format("20060102150405") + "-" + fmt.Sprintf("%08x", n)
}

// seedPack writes count versions (manifest + one file each) into dir, and, when
// currentIndex > 0, points current.json at versions[currentIndex-1]. It returns
// the versions ascending (index 0 is the oldest).
func seedPack(t *testing.T, store *storage.MemoryObjectStore, dir string, count, currentIndex int) []string {
	t.Helper()
	ctx := context.Background()
	versions := make([]string, 0, count)
	for i := 1; i <= count; i++ {
		v := seedVersion(i)
		versions = append(versions, v)
		if err := store.Put(ctx, storage.ManifestKey(dir, v), []byte("{}")); err != nil {
			t.Fatalf("seed manifest %s: %v", v, err)
		}
		if err := store.Put(ctx, storage.FileKey(dir, v, "html/index.twig"), []byte("v"+strconv.Itoa(i))); err != nil {
			t.Fatalf("seed file %s: %v", v, err)
		}
	}
	if currentIndex > 0 {
		b, err := json.Marshal(storage.CurrentPointer{Version: versions[currentIndex-1], PublishedAt: 1})
		if err != nil {
			t.Fatalf("marshal current: %v", err)
		}
		if err := store.Put(ctx, storage.CurrentKey(dir), b); err != nil {
			t.Fatalf("seed current: %v", err)
		}
	}
	return versions
}

// manifests returns the manifest versions of dir, descending (mirroring v11
// s97Manifests).
func manifests(t *testing.T, store Store, dir string) []string {
	t.Helper()
	prefix := storage.DirPrefix(dir) + "/manifest/"
	keys, err := store.List(context.Background(), prefix)
	if err != nil {
		t.Fatalf("list manifests: %v", err)
	}
	versions := make([]string, 0, len(keys))
	for _, key := range keys {
		name := strings.TrimPrefix(key, prefix)
		versions = append(versions, strings.TrimSuffix(name, ".json"))
	}
	sortedDescending(versions)
	return versions
}

// filesExist reports whether any object exists under files/{version}/.
func filesExist(t *testing.T, store Store, dir, version string) bool {
	t.Helper()
	keys, err := store.List(context.Background(), filesPrefix(dir, version))
	if err != nil {
		t.Fatalf("list files %s: %v", version, err)
	}
	return len(keys) > 0
}

func keepOf(v int) KeepReader {
	return func(context.Context) (int, error) { return v, nil }
}

func keepErr() KeepReader {
	return func(context.Context) (int, error) { return 0, errors.New("config down") }
}

// newTestPruner builds a Pruner over store/keep with the wall clock pinned to
// fixedNow.
func newTestPruner(store Store, keep KeepReader) *Pruner {
	p := New(store, keep)
	p.now = func() time.Time { return fixedNow }
	return p
}

// failDeleteStore wraps a MemoryObjectStore and injects a Delete failure for
// selected keys, mimicking v11's injected deleter closure.
type failDeleteStore struct {
	*storage.MemoryObjectStore
	failDelete func(key string) error
}

func (s *failDeleteStore) Delete(ctx context.Context, key string) error {
	if s.failDelete != nil {
		if err := s.failDelete(key); err != nil {
			return err
		}
	}
	return s.MemoryObjectStore.Delete(ctx, key)
}

func TestPruneKeepsNewestN(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	v := seedPack(t, store, testDir, 6, 6)
	p := newTestPruner(store, keepOf(3))

	got, err := p.PruneDir(context.Background(), testDir)
	if err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	want := DirResult{DeletedVersions: 3, DeletedOrphans: 0, Failures: 0}
	if got != want {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
	if m := manifests(t, store, testDir); !equalStrings(m, []string{v[5], v[4], v[3]}) {
		t.Fatalf("manifests = %v, want [%s %s %s]", m, v[5], v[4], v[3])
	}
	if filesExist(t, store, testDir, v[0]) {
		t.Fatalf("files of %s still exist, want deleted", v[0])
	}
	if filesExist(t, store, testDir, v[2]) {
		t.Fatalf("files of %s still exist, want deleted", v[2])
	}
	if !filesExist(t, store, testDir, v[3]) {
		t.Fatalf("files of %s gone, want kept", v[3])
	}
}

func TestPruneKeepsCurrentEvenIfOld(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	v := seedPack(t, store, testDir, 6, 1) // current = v1, far older than newest 3
	p := newTestPruner(store, keepOf(3))

	if _, err := p.PruneDir(context.Background(), testDir); err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	if m := manifests(t, store, testDir); !equalStrings(m, []string{v[5], v[4], v[3], v[0]}) {
		t.Fatalf("manifests = %v, want [%s %s %s %s]", m, v[5], v[4], v[3], v[0])
	}
	if !filesExist(t, store, testDir, v[0]) {
		t.Fatalf("files of current %s gone, want kept", v[0])
	}
}

func TestPruneKeepClamping(t *testing.T) {
	cases := []struct {
		name     string
		keep     int
		keepErr  bool
		wantKept int
	}{
		{"zero_clamps_to_min", 0, false, 3},
		{"negative_clamps_to_min", -5, false, 3},
		{"below_min_clamps_to_min", 2, false, 3},
		{"huge_clamps_to_max_keeps_all_12", 1000, false, 12},
		{"non_integer_falls_back", 0, true, 10},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := storage.NewMemoryObjectStore()
			seedPack(t, store, testDir, 12, 12)
			keep := keepOf(c.keep)
			if c.keepErr {
				keep = keepErr()
			}
			p := newTestPruner(store, keep)

			if _, err := p.PruneDir(context.Background(), testDir); err != nil {
				t.Fatalf("PruneDir: %v", err)
			}
			if got := len(manifests(t, store, testDir)); got != c.wantKept {
				t.Fatalf("kept = %d, want %d", got, c.wantKept)
			}
		})
	}
}

func TestPruneKeepUpperBound100(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	ctx := context.Background()
	for i := 1; i <= 105; i++ {
		if err := store.Put(ctx, storage.ManifestKey(testDir, seedVersion(i)), []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	p := newTestPruner(store, keepOf(1000))

	got, err := p.PruneDir(ctx, testDir)
	if err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	if got.DeletedVersions != 5 {
		t.Fatalf("DeletedVersions = %d, want 5", got.DeletedVersions)
	}
	if n := len(manifests(t, store, testDir)); n != 100 {
		t.Fatalf("kept = %d, want 100", n)
	}
}

func TestPruneDeletionOrderAndOrphanRetry(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	v := seedPack(t, store, testDir, 5, 5)
	fail := &failDeleteStore{MemoryObjectStore: store}
	// Fail every Delete under files/{v0}/ (the oldest version's files), matching
	// v11's injected deleter that throws on the directory delete.
	boom := errors.New("boom")
	fail.failDelete = func(key string) error {
		if strings.Contains(key, "/files/"+v[0]+"/") {
			return boom
		}
		return nil
	}
	p := newTestPruner(fail, keepOf(3))

	got, err := p.PruneDir(context.Background(), testDir)
	if err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	// v1's manifest delete succeeds, files delete fails (1 failure); the orphan
	// retry hits the same files dir again (2nd failure). v2 is deleted cleanly.
	if got.Failures != 2 || got.DeletedVersions != 1 {
		t.Fatalf("result = %+v, want failures=2 deleted_versions=1", got)
	}
	if m := manifests(t, store, testDir); !equalStrings(m, []string{v[4], v[3], v[2]}) {
		t.Fatalf("manifests = %v, want [%s %s %s]", m, v[4], v[3], v[2])
	}
	if !filesExist(t, store, testDir, v[0]) {
		t.Fatalf("files of %s gone, want still present (manifest gone, files left)", v[0])
	}

	// Second pass: the manifest is already gone, so the orphan cleanup collects
	// the leftover files with no failure.
	fail.failDelete = nil
	if _, err := p.PruneDir(context.Background(), testDir); err != nil {
		t.Fatalf("second PruneDir: %v", err)
	}
	if filesExist(t, store, testDir, v[0]) {
		t.Fatalf("files of %s still exist after retry, want deleted", v[0])
	}
}

func TestPruneOrphanGraceWindow(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	v := seedPack(t, store, testDir, 2, 2)
	ctx := context.Background()
	old := versionAt(fixedNow.Add(-2*time.Hour), 900)       // older than grace
	recent := versionAt(fixedNow.Add(-60*time.Second), 901) // within grace
	if err := store.Put(ctx, storage.FileKey(testDir, old, "html/index.twig"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, storage.FileKey(testDir, recent, "html/index.twig"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	p := newTestPruner(store, keepOf(10))

	got, err := p.PruneDir(ctx, testDir)
	if err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	if got.DeletedOrphans != 1 {
		t.Fatalf("DeletedOrphans = %d, want 1", got.DeletedOrphans)
	}
	if filesExist(t, store, testDir, old) {
		t.Fatalf("files of old orphan %s still exist, want deleted", old)
	}
	if !filesExist(t, store, testDir, recent) {
		t.Fatalf("files of recent orphan %s gone, want kept (in-progress write)", recent)
	}
	if m := manifests(t, store, testDir); !equalStrings(m, []string{v[1], v[0]}) {
		t.Fatalf("manifests = %v, want [%s %s]", m, v[1], v[0])
	}
}

func TestPruneInvalidCurrentSkipsPack(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	seedPack(t, store, testDir, 6, 0)
	ctx := context.Background()
	if err := store.Put(ctx, storage.CurrentKey(testDir), []byte("not json")); err != nil {
		t.Fatal(err)
	}
	p := newTestPruner(store, keepOf(3))

	got, err := p.PruneDir(ctx, testDir)
	if err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	if got.Failures != 1 || got.DeletedVersions != 0 {
		t.Fatalf("result = %+v, want failures=1 deleted_versions=0", got)
	}
	if n := len(manifests(t, store, testDir)); n != 6 {
		t.Fatalf("kept = %d, want 6 (nothing deleted)", n)
	}
}

func TestPruneDoesNotTouchHistoryOrDraft(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	seedPack(t, store, testDir, 6, 6)
	ctx := context.Background()
	historyKey := storage.DirPrefix(testDir) + "/history/edits/20261001000000001_x.twig"
	draftKey := storage.DirPrefix(testDir) + "/draft.json"
	if err := store.Put(ctx, historyKey, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, draftKey, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	p := newTestPruner(store, keepOf(3))

	if _, err := p.PruneDir(ctx, testDir); err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	for _, key := range []string{historyKey, draftKey} {
		if _, err := store.Get(ctx, key); err != nil {
			t.Fatalf("%s gone after prune: %v", key, err)
		}
	}
}

func TestPruneInvalidDirNameNoop(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	p := newTestPruner(store, keepOf(3))

	got, err := p.PruneDir(context.Background(), "../x")
	if err != nil {
		t.Fatalf("PruneDir: %v", err)
	}
	want := DirResult{}
	if got != want {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

func TestPruneAllListsPacksAndSums(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	seedPack(t, store, "packa", 4, 4)
	seedPack(t, store, "packb", 4, 4)
	p := newTestPruner(store, keepOf(3))

	got, err := p.PruneAll(context.Background())
	if err != nil {
		t.Fatalf("PruneAll: %v", err)
	}
	// Each of the two packs has 4 versions, keep 3 → 1 deleted per pack.
	if got.Packs != 2 || got.DeletedVersions != 2 || got.Failures != 0 {
		t.Fatalf("result = %+v, want packs=2 deleted_versions=2 failures=0", got)
	}
}

func TestPruneAllListFailureCountsOneFailure(t *testing.T) {
	store := &listFailStore{err: errors.New("s3 down")}
	p := newTestPruner(store, keepOf(3))

	got, err := p.PruneAll(context.Background())
	if err != nil {
		t.Fatalf("PruneAll: %v", err)
	}
	if got.Packs != 0 || got.Failures != 1 {
		t.Fatalf("result = %+v, want packs=0 failures=1", got)
	}
}

// listFailStore fails every List call, simulating an unreachable object store.
type listFailStore struct {
	err error
}

func (s *listFailStore) List(context.Context, string) ([]string, error) { return nil, s.err }
func (s *listFailStore) Get(context.Context, string) ([]byte, error)    { return nil, s.err }
func (s *listFailStore) Delete(context.Context, string) error           { return s.err }

func TestPrunerFailsClosedWhenMisWired(t *testing.T) {
	if _, err := New(nil, keepOf(3)).PruneAll(context.Background()); !errors.Is(err, errMissingDependency) {
		t.Fatalf("nil store PruneAll err = %v, want errMissingDependency", err)
	}
	if _, err := New(storage.NewMemoryObjectStore(), nil).PruneDir(context.Background(), testDir); !errors.Is(err, errMissingDependency) {
		t.Fatalf("nil keep PruneDir err = %v, want errMissingDependency", err)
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
