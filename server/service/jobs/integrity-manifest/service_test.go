package integritymanifest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateWritesManifestToStore(t *testing.T) {
	root := t.TempDir()
	wantHash := writeFixture(t, root, "app/main.go", "package main\n")
	store := NewMemoryObjectStore()
	svc := NewService(root, store, WithClock(fixedClock()))

	sum, err := svc.Generate(context.Background(), false)
	if err != nil {
		t.Fatalf("Generate = %v", err)
	}
	if sum.FileCount != 1 {
		t.Errorf("FileCount = %d, want 1", sum.FileCount)
	}
	if sum.GeneratedAt != "2026-12-20T00:55:12Z" {
		t.Errorf("GeneratedAt = %q", sum.GeneratedAt)
	}
	if sum.IncludeVendor {
		t.Errorf("IncludeVendor = true, want false")
	}

	raw, ok := store.Bytes(ManifestKey)
	if !ok {
		t.Fatalf("manifest not written to key %s", ManifestKey)
	}
	m, err := decodeManifest(raw)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if m.FileCount != 1 || m.Files["app/main.go"] != wantHash || m.GeneratedAt != sum.GeneratedAt {
		t.Errorf("decoded manifest mismatch: %+v", m)
	}
}

func TestGenerateWireShapeMatchesV11(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "x")
	store := NewMemoryObjectStore()
	svc := NewService(root, store, WithClock(fixedClock()))

	if _, err := svc.Generate(context.Background(), false); err != nil {
		t.Fatalf("Generate = %v", err)
	}
	raw, _ := store.Bytes(ManifestKey)
	// The safety package's ManifestStore decodes snake_case keys; assert the
	// wire JSON carries exactly those field names (no Go-style capitalised keys).
	for _, want := range []string{`"generated_at"`, `"include_vendor"`, `"file_count"`, `"files"`} {
		if !containsJSON(raw, want) {
			t.Errorf("wire JSON missing %s: %s", want, raw)
		}
	}
	if containsJSON(raw, `"GeneratedAt"`) || containsJSON(raw, `"IncludeVendor"`) || containsJSON(raw, `"FileCount"`) {
		t.Errorf("wire JSON leaks Go field names: %s", raw)
	}
}

func TestGenerateFailClosedOnStoreFailure(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "x")
	store := NewMemoryObjectStore()
	store.SetFailPut(errStorageDown)
	svc := NewService(root, store, WithClock(fixedClock()))

	_, err := svc.Generate(context.Background(), false)
	if err == nil {
		t.Fatalf("Generate returned nil error on store failure")
	}
	if !errors.Is(err, ErrStorageUnreachable) {
		t.Errorf("Generate error = %v, want ErrStorageUnreachable", err)
	}
	if Code(err) != CodeStorageUnreachable {
		t.Errorf("Code(err) = %q, want %q", Code(err), CodeStorageUnreachable)
	}
	if store.Has(ManifestKey) {
		t.Errorf("manifest key written despite store failure")
	}
}

func TestGenerateFailClosedOnNilStore(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "x")
	svc := NewService(root, nil)

	_, err := svc.Generate(context.Background(), false)
	if !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("Generate with nil store = %v, want ErrStorageUnavailable", err)
	}
	if Code(err) != CodeStorageUnreachable {
		t.Errorf("Code(err) = %q, want %q", Code(err), CodeStorageUnreachable)
	}
}

func TestGenerateFailClosedOnScanError(t *testing.T) {
	store := NewMemoryObjectStore()
	svc := NewService(filepath.Join(t.TempDir(), "missing"), store)

	if _, err := svc.Generate(context.Background(), false); err == nil {
		t.Fatalf("Generate on missing root returned nil error")
	}
	if store.Has(ManifestKey) {
		t.Errorf("manifest key written despite scan failure")
	}
}

func TestGenerateBundleWritesLocalFile(t *testing.T) {
	root := t.TempDir()
	wantHash := writeFixture(t, root, "app/main.go", "x")
	bundle := filepath.Join(root, "out", "integrity-manifest.json")
	if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
		t.Fatalf("mkdir bundle parent: %v", err)
	}
	svc := NewService(root, nil, WithClock(fixedClock()), WithBundlePath(bundle))

	sum, err := svc.GenerateBundle(context.Background(), false)
	if err != nil {
		t.Fatalf("GenerateBundle = %v", err)
	}
	if sum.FileCount != 1 {
		t.Errorf("FileCount = %d, want 1", sum.FileCount)
	}

	raw, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatalf("read bundle: %v", err)
	}
	m, err := decodeManifest(raw)
	if err != nil {
		t.Fatalf("decode bundle: %v", err)
	}
	if m.Files["app/main.go"] != wantHash {
		t.Errorf("bundle hash = %q, want %q", m.Files["app/main.go"], wantHash)
	}
	if _, ok := m.Files[BundleFile]; ok {
		t.Errorf("bundle listed itself")
	}
}

func TestGenerateBundleFailClosedOnWriteFailure(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "x")
	svc := NewService(root, nil, WithWriteFile(func(string, []byte, fs.FileMode) error {
		return errors.New("disk full")
	}))

	_, err := svc.GenerateBundle(context.Background(), false)
	if !errors.Is(err, ErrBundleWriteFailed) {
		t.Fatalf("GenerateBundle = %v, want ErrBundleWriteFailed", err)
	}
	if Code(err) != CodeBundleWriteFailed {
		t.Errorf("Code(err) = %q, want %q", Code(err), CodeBundleWriteFailed)
	}
}

func TestGenerateIncludeVendorAffectsCount(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "x")
	writeFixture(t, root, "vendor/dep.go", "y")
	store := NewMemoryObjectStore()
	svc := NewService(root, store, WithClock(fixedClock()))

	without, err := svc.Generate(context.Background(), false)
	if err != nil {
		t.Fatalf("Generate(false) = %v", err)
	}
	if without.FileCount != 1 {
		t.Errorf("FileCount(false) = %d, want 1", without.FileCount)
	}

	with, err := svc.Generate(context.Background(), true)
	if err != nil {
		t.Fatalf("Generate(true) = %v", err)
	}
	if with.FileCount != 2 {
		t.Errorf("FileCount(true) = %d, want 2", with.FileCount)
	}
}

// containsJSON is a cheap substring check for asserting wire-field presence.
func containsJSON(raw []byte, sub string) bool {
	return strings.Contains(string(raw), sub)
}
