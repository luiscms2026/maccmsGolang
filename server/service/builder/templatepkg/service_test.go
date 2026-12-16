package templatepkg

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// baseTime is the deterministic clock base for the tests. The millisecond part
// is 0, so the history snapshot timestamp is baseTime formatted YmdHis + "000".
var baseTime = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

// fixedClock returns a fixed time until the test advances it.
type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

// seqRand is a deterministic io.Reader yielding the 4-byte big-endian counter
// 00000000, 00000001, ... so consecutive versions never collide.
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

// newTestService builds a Service with a deterministic clock and version suffix.
func newTestService(store storage.ObjectStore) (*Service, *fixedClock) {
	clock := &fixedClock{t: baseTime}
	s := New(store)
	s.now = clock.Now
	s.rand = &seqRand{}
	return s, clock
}

// installBaseline installs a single-file package (index.twig) as the current
// version via the storage sub-package's publish path, so the dir exists with an
// active current.json pointer.
func installBaseline(t *testing.T, store storage.ObjectStore, dir, content string) {
	t.Helper()
	ctx := context.Background()
	if _, err := storage.New(store).RebuildPageBuilderTheme(ctx, dir, map[string]string{"index.twig": content}, nil); err != nil {
		t.Fatalf("install baseline: %v", err)
	}
}

// TestTreeListsFiles verifies Tree lists the current manifest entries with the
// v11 editable flag (info.ini-like non-whitelisted files are editable=false).
func TestTreeListsFiles(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)

	ctx := context.Background()
	// Two editable files and one non-whitelisted file (info.ini).
	files := map[string]string{
		"index.twig":  "<h1>hello</h1>",
		"asset/a.css": "body{}",
		"info.ini":    "name=My",
	}
	if _, err := storage.New(store).RebuildPageBuilderTheme(ctx, testDir, files, nil); err != nil {
		t.Fatalf("install: %v", err)
	}

	items, err := svc.Tree(ctx, testDir)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("Tree returned %d items, want 3", len(items))
	}
	byPath := map[string]FileEntry{}
	for _, it := range items {
		byPath[it.Path] = it
	}
	if !byPath["index.twig"].Editable {
		t.Errorf("index.twig editable = false, want true")
	}
	if !byPath["asset/a.css"].Editable {
		t.Errorf("asset/a.css editable = false, want true")
	}
	if byPath["info.ini"].Editable {
		t.Errorf("info.ini editable = true, want false")
	}
	if byPath["index.twig"].Size != len("<h1>hello</h1>") {
		t.Errorf("index.twig size = %d, want %d", byPath["index.twig"].Size, len("<h1>hello</h1>"))
	}
}

// TestReadFileNotFound verifies ReadFile maps a missing file to not_found and an
// invalid relpath to validation_failed.
func TestReadFileNotFound(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()

	if _, err := svc.ReadFile(ctx, testDir, "nope.twig"); err == nil {
		t.Fatal("ReadFile(nope.twig) = nil, want not_found")
	} else if got := Code(err); got != "not_found" {
		t.Fatalf("ReadFile(nope.twig) Code = %q, want not_found", got)
	}

	if _, err := svc.ReadFile(ctx, testDir, "index.php"); err == nil {
		t.Fatal("ReadFile(index.php) = nil, want validation_failed")
	} else if got := Code(err); got != "validation_failed" {
		t.Fatalf("ReadFile(index.php) Code = %q, want validation_failed", got)
	}
}

// TestDeleteFile verifies DeleteFile removes the file from the new version while
// other files survive, and deleting a missing file is not_found.
func TestDeleteFile(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)

	ctx := context.Background()
	if _, err := storage.New(store).RebuildPageBuilderTheme(ctx, testDir, map[string]string{
		"index.twig": "index",
		"vod.twig":   "vod",
	}, nil); err != nil {
		t.Fatalf("install: %v", err)
	}

	if _, err := svc.DeleteFile(ctx, testDir, "vod.twig"); err != nil {
		t.Fatalf("DeleteFile(vod.twig): %v", err)
	}

	if _, err := svc.ReadFile(ctx, testDir, "vod.twig"); err == nil {
		t.Fatal("ReadFile(vod.twig) after delete = nil, want not_found")
	} else if got := Code(err); got != "not_found" {
		t.Fatalf("ReadFile(vod.twig) Code = %q, want not_found", got)
	}

	got, err := svc.ReadFile(ctx, testDir, "index.twig")
	if err != nil {
		t.Fatalf("ReadFile(index.twig): %v", err)
	}
	if got.Content != "index" {
		t.Fatalf("index.twig = %q, want %q (survives)", got.Content, "index")
	}

	// Deleting the already-deleted file is not_found.
	if _, err := svc.DeleteFile(ctx, testDir, "vod.twig"); err == nil {
		t.Fatal("DeleteFile(vod.twig) again = nil, want not_found")
	} else if got := Code(err); got != "not_found" {
		t.Fatalf("DeleteFile(vod.twig) again Code = %q, want not_found", got)
	}
}

// TestSaveCSSAndServerCodeRejected verifies the non-twig editable path: a valid
// asset CSS saves, and one smuggling server code is rejected template_file_rejected.
func TestSaveCSSAndServerCodeRejected(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	installBaseline(t, store, testDir, "baseline")

	ctx := context.Background()

	if _, err := svc.SaveFile(ctx, testDir, "asset/app.css", "body{color:red}"); err != nil {
		t.Fatalf("SaveFile(asset/app.css): %v", err)
	}

	if _, err := svc.SaveFile(ctx, testDir, "asset/app.css", "body{}<?php echo 1; ?>"); err == nil {
		t.Fatal("SaveFile(css with server code) = nil, want template_file_rejected")
	} else if got := Code(err); got != "template_file_rejected" {
		t.Fatalf("Code = %q, want template_file_rejected", got)
	}
}

// TestDirInvalidNameRejected verifies an invalid dir name is validation_failed and
// a valid-but-missing dir is template_invalid.
func TestDirValidation(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	svc, _ := newTestService(store)
	ctx := context.Background()

	if _, err := svc.Tree(ctx, "../etc"); err == nil {
		t.Fatal("Tree(../etc) = nil, want validation_failed")
	} else if got := Code(err); got != "validation_failed" {
		t.Fatalf("Tree(../etc) Code = %q, want validation_failed", got)
	}

	if _, err := svc.Tree(ctx, "does-not-exist"); err == nil {
		t.Fatal("Tree(does-not-exist) = nil, want template_invalid")
	} else if got := Code(err); got != "template_invalid" {
		t.Fatalf("Tree(does-not-exist) Code = %q, want template_invalid", got)
	}
}

// TestHistoryEditKeyLayout pins the history snapshot key to the v11 layout.
func TestHistoryEditKeyLayout(t *testing.T) {
	const (
		dir       = "my-theme"
		timestamp = "20261215203905000"
		relpath   = "index.twig"
	)
	key := historyEditKey(dir, timestamp, relpath, "twig")
	if !strings.HasPrefix(key, "templates/my-theme/history/edits/") {
		t.Fatalf("historyEditKey = %q, want prefix templates/my-theme/history/edits/", key)
	}
	if !strings.HasSuffix(key, "_"+relpathDigest(relpath)+".twig") {
		t.Fatalf("historyEditKey = %q, want suffix _%s.twig", key, relpathDigest(relpath))
	}
	if !strings.Contains(key, timestamp+"_") {
		t.Fatalf("historyEditKey = %q, want to contain %q_", key, timestamp)
	}
}
