package templatelist

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// TestD06 is the domain-06 builder entry. V39986 covers the available-template
// list acceptance (v11 TemplateListService.php list/:58, trace.tsv V39986,
// routes.tsv GET /admin/templates): the three builtin themes plus the
// object-storage-installed dynamic packages merged, deduplicated and sorted;
// illegal dir names filtered without error; and an empty store returning exactly
// the three builtin themes. All data is synthetic and exercised only over
// storage.ObjectStore (MemoryObjectStore); the HTTP route and the template.read
// permission envelope are the integrator's wiring, not wired here.
func TestD06(t *testing.T) {
	t.Run("V39986", func(t *testing.T) {
		t.Run("builtin_plus_installed_dynamic_merged_sorted", testV39986Merged)
		t.Run("illegal_dir_name_filtered_no_error", testV39986IllegalDirFiltered)
		t.Run("empty_storage_returns_three_builtin", testV39986EmptyStorage)
		t.Run("dir_without_installed_version_excluded", testV39986NoInstalledVersion)
		t.Run("list_is_read_only", testV39986ListReadOnly)
	})
}

// testV39986Merged verifies the positive case: the three builtin themes plus
// the installed dynamic packages appear together, deduplicated and sorted.
// The dynamic packages are installed through the real storage write path so
// their provenance + manifest satisfy the InstalledVersion criterion.
func testV39986Merged(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryObjectStore()
	pkgs := storage.New(store)

	for dir, files := range map[string]map[string]string{
		"mypack": {"index.twig": "<h1>mypack</h1>"},
		"ztheme": {"index.twig": "<h1>ztheme</h1>"},
	} {
		if _, err := pkgs.InstallMarketVersion(ctx, dir, files, map[string]any{"name": dir}); err != nil {
			t.Fatalf("install %s: %v", dir, err)
		}
	}

	got, err := New(store).List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want := []string{"default", "kanju", "lulu", "mypack", "ztheme"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %v, want %v", got, want)
	}
}

// testV39986IllegalDirFiltered verifies the negative case: object keys whose
// dir-name segment does not match isValidName are dropped without error, even
// when the offending dir is otherwise "installed" (provenance + manifest
// present), while a legitimately installed package alongside them is still
// returned. Raw keys are written directly to the store (bypassing the service
// write path, which itself rejects illegal dir names) to simulate object
// storage containing hostile/odd names.
func testV39986IllegalDirFiltered(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryObjectStore()

	// Fully-installed dirs (provenance + manifest ⇒ InstalledVersion non-empty)
	// whose names are nonetheless invalid: whitespace, non-ASCII, dot, and an
	// over-60-char name respectively.
	illegal := []string{
		"bad name",
		"中文",
		"a.b",
		strings.Repeat("x", 61),
	}
	for _, dir := range illegal {
		for _, key := range []string{
			"templates/" + dir + "/provenance/v1.json",
			"templates/" + dir + "/manifest/v1.json",
		} {
			if err := store.Put(ctx, key, []byte("{}")); err != nil {
				t.Fatalf("seed %s: %v", key, err)
			}
		}
	}
	// Path-traversal segment ".." extracted by dirName must also be dropped.
	if err := store.Put(ctx, "templates/../evil/current.json", []byte("{}")); err != nil {
		t.Fatalf("seed traversal: %v", err)
	}

	// One valid dynamic package to prove coexistence with the illegal names.
	if _, err := storage.New(store).InstallMarketVersion(ctx, "mypack",
		map[string]string{"index.twig": "<h1>x</h1>"}, map[string]any{"name": "mypack"}); err != nil {
		t.Fatalf("install mypack: %v", err)
	}

	got, err := New(store).List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v, want nil (illegal names filtered, not an error)", err)
	}
	want := []string{"default", "kanju", "lulu", "mypack"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %v, want %v", got, want)
	}
}

// testV39986EmptyStorage verifies the boundary case: an empty object store
// yields exactly the three builtin themes.
func testV39986EmptyStorage(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryObjectStore()

	got, err := New(store).List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want := []string{"default", "kanju", "lulu"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %v, want %v", got, want)
	}
}

// testV39986NoInstalledVersion verifies the InstalledVersion criterion: a dir
// name that is format-valid but has no installed version (only a current.json
// pointer, or a provenance whose manifest was never written) is not listed.
func testV39986NoInstalledVersion(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		keys []string
	}{
		{
			name: "current_pointer_only",
			keys: []string{"templates/ghost/current.json"},
		},
		{
			name: "provenance_without_manifest",
			keys: []string{"templates/orphan/provenance/20261215203905-00000000.json"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := storage.NewMemoryObjectStore()
			for _, key := range tc.keys {
				if err := store.Put(ctx, key, []byte("{}")); err != nil {
					t.Fatalf("seed %s: %v", key, err)
				}
			}

			got, err := New(store).List(ctx)
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			want := []string{"default", "kanju", "lulu"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("List() = %v, want %v (no installed version ⇒ excluded)", got, want)
			}
		})
	}
}

// testV39986ListReadOnly verifies List never writes an object: the store's keys
// and object count are unchanged after a call.
func testV39986ListReadOnly(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryObjectStore()
	if _, err := storage.New(store).InstallMarketVersion(ctx, "mypack",
		map[string]string{"index.twig": "<h1>x</h1>"}, map[string]any{"name": "mypack"}); err != nil {
		t.Fatalf("install mypack: %v", err)
	}

	before := store.Keys()
	if _, err := New(store).List(ctx); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	after := store.Keys()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("List() mutated object storage: keys before=%v after=%v", before, after)
	}
	if store.ObjectCount() != len(before) {
		t.Fatalf("object count changed: %d -> %d", len(before), store.ObjectCount())
	}
}
