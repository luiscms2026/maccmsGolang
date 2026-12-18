package templatemarket

import (
	"archive/zip"
	"bytes"
	"os"
	"strings"
	"testing"
)

// buildZip builds an in-memory zip archive from relpath -> content.
func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractZip(t *testing.T) {
	body := buildZip(t, map[string]string{
		"html/index.twig": "hello",
		"asset/app.css":   "body{}",
		"asset/":          "", // directory entry
	})
	files, err := extractZip(body)
	if err != nil {
		t.Fatalf("extractZip: %v", err)
	}
	if len(files) != 2 || files["html/index.twig"] != "hello" || files["asset/app.css"] != "body{}" {
		t.Fatalf("files = %v", files)
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../evil.twig")
	w.Write([]byte("x"))
	zw.Close()

	if _, err := extractZip(buf.Bytes()); err == nil {
		t.Fatal("extractZip accepted ../ traversal")
	}
}

func TestExtractZipRejectsSymlink(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "link.twig"}
	h.SetMode(os.ModeSymlink | 0777) // symlink mode bits
	w, _ := zw.CreateHeader(h)
	w.Write([]byte("target"))
	zw.Close()

	if _, err := extractZip(buf.Bytes()); err == nil {
		t.Fatal("extractZip accepted a symlink entry")
	}
}

func TestExtractZipRejectsInvalid(t *testing.T) {
	if _, err := extractZip([]byte("not a zip")); err == nil {
		t.Fatal("extractZip accepted garbage")
	}
}

func TestNormalizeZipName(t *testing.T) {
	valid := map[string]string{
		"html/index.twig": "html/index.twig",
		"./html/x.twig":   "html/x.twig",
		"a//b.twig":       "a/b.twig",
		"dir/":            "dir",
	}
	for in, want := range valid {
		got, ok := normalizeZipName(in)
		if !ok || got != want {
			t.Errorf("normalizeZipName(%q) = (%q, %v), want (%q, true)", in, got, ok, want)
		}
	}
	invalid := []string{"", "a/../b.twig", "/abs.twig", `a\b.twig`, "nul\x00.twig", "a%00b.twig", "C:/x.twig"}
	for _, in := range invalid {
		if _, ok := normalizeZipName(in); ok {
			t.Errorf("normalizeZipName(%q) = ok, want unsafe", in)
		}
	}
}

func TestExtractZipTotalLimit(t *testing.T) {
	// A single file just over the per-file limit (compressed as one entry).
	big := strings.Repeat("a", maxZipFileBytes+1)
	body := buildZip(t, map[string]string{"html/big.twig": big})
	if _, err := extractZip(body); err == nil {
		t.Fatal("extractZip accepted an oversized file")
	}
}
