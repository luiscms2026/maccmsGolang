package integritymanifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFixture creates a file under root at rel (with forward slashes) containing
// content and returns its expected lowercase sha256 hex.
func writeFixture(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(append([]string{root}, strings.Split(rel, "/")...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	sum := sha256Hex([]byte(content))
	return sum
}

func TestScanLocalFilesHashesRegularFiles(t *testing.T) {
	root := t.TempDir()
	wantA := writeFixture(t, root, "app/index.go", "package main\n")
	wantB := writeFixture(t, root, "config/config.yaml", "debug: true\n")
	writeFixture(t, root, "sub/dir/deep.txt", "deep")

	got, err := ScanLocalFiles(root, false)
	if err != nil {
		t.Fatalf("ScanLocalFiles = %v", err)
	}
	if got["app/index.go"] != wantA {
		t.Errorf("app/index.go hash = %q, want %q", got["app/index.go"], wantA)
	}
	if got["config/config.yaml"] != wantB {
		t.Errorf("config/config.yaml hash = %q, want %q", got["config/config.yaml"], wantB)
	}
	if got["sub/dir/deep.txt"] == "" {
		t.Errorf("sub/dir/deep.txt missing from scan")
	}
	// Paths use forward slashes, never OS separators.
	for p := range got {
		if strings.ContainsRune(p, '\\') {
			t.Errorf("path %q uses backslash, want forward slash", p)
		}
	}
}

func TestScanLocalFilesExcludesTopLevel(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".env", "REVISION", "docs", "admin-ui", "docker", "AGENTS.md", "CLAUDE.md", ".gitignore", "phpunit.xml"} {
		writeFixture(t, root, name, "x")
	}
	writeFixture(t, root, "app/keep.go", "keep")

	got, err := ScanLocalFiles(root, false)
	if err != nil {
		t.Fatalf("ScanLocalFiles = %v", err)
	}
	for _, name := range []string{".env", "REVISION", "docs", "admin-ui", "docker", "AGENTS.md", "CLAUDE.md", ".gitignore", "phpunit.xml"} {
		if _, ok := got[name]; ok {
			t.Errorf("excluded top-level %q still present", name)
		}
	}
	if _, ok := got["app/keep.go"]; !ok {
		t.Errorf("app/keep.go missing")
	}
}

func TestScanLocalFilesExcludesNestedPrefix(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "public/storage/user/data.bin", "user data")
	writeFixture(t, root, "public/index.php", "<?php\n")
	writeFixture(t, root, "public/static/app.css", "body{}\n")

	got, err := ScanLocalFiles(root, false)
	if err != nil {
		t.Fatalf("ScanLocalFiles = %v", err)
	}
	if _, ok := got["public/storage/user/data.bin"]; ok {
		t.Errorf("public/storage nested prefix not excluded")
	}
	if _, ok := got["public/index.php"]; !ok {
		t.Errorf("public/index.php missing (public root should be included)")
	}
	if _, ok := got["public/static/app.css"]; !ok {
		t.Errorf("public/static/app.css missing")
	}
}

func TestScanLocalFilesVendorGatedByFlag(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "main")
	writeFixture(t, root, "vendor/dep/lib.go", "dep")

	without, err := ScanLocalFiles(root, false)
	if err != nil {
		t.Fatalf("ScanLocalFiles(false) = %v", err)
	}
	if _, ok := without["vendor/dep/lib.go"]; ok {
		t.Errorf("vendor included when includeVendor=false")
	}
	if _, ok := without["app/main.go"]; !ok {
		t.Errorf("app/main.go missing")
	}

	with, err := ScanLocalFiles(root, true)
	if err != nil {
		t.Fatalf("ScanLocalFiles(true) = %v", err)
	}
	if _, ok := with["vendor/dep/lib.go"]; !ok {
		t.Errorf("vendor not included when includeVendor=true")
	}
}

func TestScanLocalFilesSkipsSymlinks(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "app/main.go", "main")
	if err := os.Symlink(filepath.Join(root, "app", "main.go"), filepath.Join(root, "app", "link.go")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	got, err := ScanLocalFiles(root, false)
	if err != nil {
		t.Fatalf("ScanLocalFiles = %v", err)
	}
	if _, ok := got["app/link.go"]; ok {
		t.Errorf("symlink app/link.go was hashed")
	}
	if _, ok := got["app/main.go"]; !ok {
		t.Errorf("app/main.go missing")
	}
}

func TestScanLocalFilesFailOnMissingRoot(t *testing.T) {
	if _, err := ScanLocalFiles(filepath.Join(t.TempDir(), "does-not-exist"), false); err == nil {
		t.Fatalf("ScanLocalFiles missing root returned nil error")
	}
}

func TestScanLocalFilesBundleFileExcluded(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, BundleFile, "{}")
	writeFixture(t, root, "app/main.go", "main")

	got, err := ScanLocalFiles(root, false)
	if err != nil {
		t.Fatalf("ScanLocalFiles = %v", err)
	}
	if _, ok := got[BundleFile]; ok {
		t.Errorf("bundle file %s was included in its own scan", BundleFile)
	}
	if _, ok := got["app/main.go"]; !ok {
		t.Errorf("app/main.go missing")
	}
}
