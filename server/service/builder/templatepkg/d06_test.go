package templatepkg

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// TestD06 is the domain-06 builder entry for this slice (online file tree/read/
// save/delete + ThemeGate equivalent + edit snapshot history). It groups the
// G01/G02/G03 acceptance cases under stable sub-test names so
// `go test -run '^TestD06$'` selects every case below instead of silently
// matching zero tests.
func TestD06(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("unregistered_filter_rejected_existing_unchanged", testG01UnregisteredFilterRejected)
		t.Run("unregistered_function_rejected", testG01UnregisteredFunctionRejected)
		t.Run("whitelisted_theme_asset_accepted", testG01ThemeAssetAccepted)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("path_traversal_rejected_zero_write", testG02PathTraversalRejected)
		t.Run("non_editable_extension_rejected_zero_write", testG02NonEditableExtensionRejected)
		t.Run("delete_traversal_rejected_zero_write", testG02DeleteTraversalRejected)
	})
	t.Run("G03", func(t *testing.T) {
		t.Run("two_saves_two_snapshots_rollback_earliest", testG03TwoSavesRollbackEarliest)
		t.Run("invalid_timestamp_format_rejected", testG03InvalidTimestampRejected)
		t.Run("missing_snapshot_not_found", testG03MissingSnapshotNotFound)
	})
}

const testDir = "mydir"

// testG01UnregisteredFilterRejected verifies the acceptance "含未登记过滤器文本
// 保存→422 template_file_rejected 且已存内容不变": saving `{{ x|sort }}` (the
// contract blacklist `|sort`) is rejected with template_file_rejected and the
// stored content is untouched.
func testG01UnregisteredFilterRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "safe-baseline")

	ctx := context.Background()
	_, err := svc.SaveFile(ctx, testDir, "index.twig", "{{ x|sort }}")
	if err == nil {
		t.Fatal("SaveFile({{ x|sort }}) = nil, want rejection")
	}
	if got := Code(err); got != "template_file_rejected" {
		t.Fatalf("Code = %q, want template_file_rejected", got)
	}
	if d := Detail(err); !strings.Contains(d, "sort") {
		t.Fatalf("Detail = %q, want contains \"sort\"", d)
	}

	got, err := svc.ReadFile(ctx, testDir, "index.twig")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got.Content != "safe-baseline" {
		t.Fatalf("content after reject = %q, want %q (unchanged)", got.Content, "safe-baseline")
	}
}

// testG01UnregisteredFunctionRejected verifies the whitelist-function half of the
// gate: an unregistered function (`evil`) fails the Go-template parse and is
// reported as a sandbox violation -> template_file_rejected.
func testG01UnregisteredFunctionRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	_, err := svc.SaveFile(ctx, testDir, "index.twig", "{{ evil() }}")
	if err == nil {
		t.Fatal("SaveFile({{ evil() }}) = nil, want rejection")
	}
	if got := Code(err); got != "template_file_rejected" {
		t.Fatalf("Code = %q, want template_file_rejected", got)
	}
	if d := Detail(err); !strings.Contains(d, "not defined") {
		t.Fatalf("Detail = %q, want contains \"not defined\"", d)
	}
}

// testG01ThemeAssetAccepted verifies the counter-example: legal theme()/asset()
// calls pass the gate and save successfully (200).
func testG01ThemeAssetAccepted(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	// Go template functions use space-separated arguments (no parentheses),
	// unlike Twig's theme()/asset() — this is the Go equivalent of the
	// acceptance's "合法 theme()/asset() 调用应 200".
	content := `{{ theme "logo" }}{{ asset "app.css" }}`
	res, err := svc.SaveFile(ctx, testDir, "index.twig", content)
	if err != nil {
		t.Fatalf("SaveFile(theme/asset) = %v, want nil", err)
	}
	if res.Version == "" {
		t.Fatal("SaveFile returned empty version")
	}

	got, err := svc.ReadFile(ctx, testDir, "index.twig")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got.Content != content {
		t.Fatalf("content = %q, want %q", got.Content, content)
	}
}

// testG02PathTraversalRejected verifies path traversal (`../`) is rejected with
// validation_failed and writes zero objects.
func testG02PathTraversalRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	before := store.ObjectCount()

	for _, relpath := range []string{"../x.twig", "a/../x.twig", "../../etc/passwd"} {
		_, err := svc.SaveFile(ctx, testDir, relpath, "x")
		if err == nil {
			t.Fatalf("SaveFile(%q) = nil, want validation_failed", relpath)
		}
		if got := Code(err); got != "validation_failed" {
			t.Fatalf("SaveFile(%q) Code = %q, want validation_failed", relpath, got)
		}
	}
	if got := store.ObjectCount(); got != before {
		t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
	}
}

// testG02NonEditableExtensionRejected verifies a non-.twig extension outside the
// editable whitelist is rejected with validation_failed and writes zero objects.
func testG02NonEditableExtensionRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	before := store.ObjectCount()

	for _, relpath := range []string{"index.php", "index.html", "index.js", "index.phtml"} {
		_, err := svc.SaveFile(ctx, testDir, relpath, "x")
		if err == nil {
			t.Fatalf("SaveFile(%q) = nil, want validation_failed", relpath)
		}
		if got := Code(err); got != "validation_failed" {
			t.Fatalf("SaveFile(%q) Code = %q, want validation_failed", relpath, got)
		}
	}
	if got := store.ObjectCount(); got != before {
		t.Fatalf("object count = %d, want %d (zero write on reject)", got, before)
	}
}

// testG02DeleteTraversalRejected verifies the DELETE path-traversal half of the
// acceptance also writes zero objects.
func testG02DeleteTraversalRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	before := store.ObjectCount()

	if _, err := svc.DeleteFile(ctx, testDir, "../x.twig"); err == nil {
		t.Fatal("DeleteFile(../x.twig) = nil, want validation_failed")
	} else if got := Code(err); got != "validation_failed" {
		t.Fatalf("DeleteFile Code = %q, want validation_failed", got)
	}
	if got := store.ObjectCount(); got != before {
		t.Fatalf("object count = %d, want %d (zero write)", got, before)
	}
}

// testG03TwoSavesRollbackEarliest verifies the acceptance "连续两次保存产生两条
// 快照、按更早 timestamp 回滚读到第一份": two saves produce two snapshots, and
// rolling back to the earliest timestamp restores the first content.
func testG03TwoSavesRollbackEarliest(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, clock := newTestService(store)
	installBaseline(t, store, testDir, "baseline-content")

	ctx := context.Background()

	if _, err := svc.SaveFile(ctx, testDir, "index.twig", "version-a"); err != nil {
		t.Fatalf("save version-a: %v", err)
	}
	clock.t = clock.t.Add(time.Second)
	if _, err := svc.SaveFile(ctx, testDir, "index.twig", "version-b"); err != nil {
		t.Fatalf("save version-b: %v", err)
	}

	items, err := svc.FileHistory(ctx, testDir, "index.twig")
	if err != nil {
		t.Fatalf("FileHistory: %v", err)
	}
	if len(items) < 2 {
		t.Fatalf("FileHistory returned %d snapshots, want >= 2", len(items))
	}

	// Items are sorted newest-first; the last item is the earliest timestamp.
	oldest := items[len(items)-1].Timestamp

	res, err := svc.RollbackFile(ctx, testDir, "index.twig", oldest)
	if err != nil {
		t.Fatalf("RollbackFile(%q): %v", oldest, err)
	}
	if res.Path != "index.twig" {
		t.Fatalf("rollback path = %q, want index.twig", res.Path)
	}

	got, err := svc.ReadFile(ctx, testDir, "index.twig")
	if err != nil {
		t.Fatalf("ReadFile after rollback: %v", err)
	}
	if got.Content != "baseline-content" {
		t.Fatalf("content after rollback = %q, want %q (first content)", got.Content, "baseline-content")
	}
}

// testG03InvalidTimestampRejected verifies a non-17-digit timestamp is rejected
// with validation_failed.
func testG03InvalidTimestampRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	if _, err := svc.SaveFile(ctx, testDir, "index.twig", "seed"); err != nil {
		t.Fatalf("seed save: %v", err)
	}

	for _, ts := range []string{"123", "2026121520390500", "202612152039050000", "not-a-timestamp", "2026121520390500a"} {
		_, err := svc.RollbackFile(ctx, testDir, "index.twig", ts)
		if err == nil {
			t.Fatalf("RollbackFile(%q) = nil, want validation_failed", ts)
		}
		if got := Code(err); got != "validation_failed" {
			t.Fatalf("RollbackFile(%q) Code = %q, want validation_failed", ts, got)
		}
	}
}

// testG03MissingSnapshotNotFound verifies a valid-format 17-digit timestamp that
// has no snapshot is reported as not_found (404), mirroring the v11 HttpTest.
func testG03MissingSnapshotNotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()
	if _, err := svc.SaveFile(ctx, testDir, "index.twig", "seed"); err != nil {
		t.Fatalf("seed save: %v", err)
	}

	_, err := svc.RollbackFile(ctx, testDir, "index.twig", "20200101000000000")
	if err == nil {
		t.Fatal("RollbackFile(missing) = nil, want not_found")
	}
	if got := Code(err); got != "not_found" {
		t.Fatalf("Code = %q, want not_found", got)
	}
}
