package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pkg = "example.com/proj/server/domain/01-admin"

// ev returns a single `go test -json` line. Empty test means package-level.
func ev(action, pkgName, test string) string {
	b, _ := json.Marshal(map[string]string{"Action": action, "Package": pkgName, "Test": test})
	return string(b)
}

func stream(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

func run(manifest []expectation, in string) (code int, out string) {
	var stdout, stderr bytes.Buffer
	code = verify(manifest, strings.NewReader(in), &stdout, &stderr)
	return code, stdout.String() + stderr.String()
}

func TestAllPass(t *testing.T) {
	m := []expectation{{pkg, "TestA"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("pass", pkg, "TestA"),
	)
	code, out := run(m, in)
	if code != 0 {
		t.Fatalf("want exit 0, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "PASS") {
		t.Fatalf("want PASS in output, got:\n%s", out)
	}
}

func TestSubtestPass(t *testing.T) {
	m := []expectation{{pkg, "TestA/Sub"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("run", pkg, "TestA/Sub"),
		ev("pass", pkg, "TestA/Sub"),
		ev("pass", pkg, "TestA"),
	)
	if code, out := run(m, in); code != 0 {
		t.Fatalf("want exit 0, got %d\n%s", code, out)
	}
}

func TestMissingNoRunEvent(t *testing.T) {
	m := []expectation{{pkg, "TestA"}}
	code, out := run(m, "")
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "MISSING") || !strings.Contains(out, "ZERO-TESTS") {
		t.Fatalf("want MISSING and ZERO-TESTS, got:\n%s", out)
	}
}

func TestSkipFails(t *testing.T) {
	m := []expectation{{pkg, "TestA"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("skip", pkg, "TestA"),
	)
	if code, out := run(m, in); code != 1 || !strings.Contains(out, "SKIP") {
		t.Fatalf("want exit 1 with SKIP, got %d\n%s", code, out)
	}
}

func TestFailFails(t *testing.T) {
	m := []expectation{{pkg, "TestA"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("fail", pkg, "TestA"),
	)
	if code, out := run(m, in); code != 1 || !strings.Contains(out, "FAIL") {
		t.Fatalf("want exit 1 with FAIL, got %d\n%s", code, out)
	}
}

func TestParentRanSubtestMissing(t *testing.T) {
	m := []expectation{{pkg, "TestA/Sub"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("pass", pkg, "TestA"),
	)
	code, out := run(m, in)
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "parent TestA ran") {
		t.Fatalf("want parent-only hint, got:\n%s", out)
	}
}

func TestIncompleteFails(t *testing.T) {
	m := []expectation{{pkg, "TestA"}}
	in := stream(ev("run", pkg, "TestA"))
	if code, out := run(m, in); code != 1 || !strings.Contains(out, "INCOMPLETE") {
		t.Fatalf("want exit 1 with INCOMPLETE, got %d\n%s", code, out)
	}
}

func TestPackageSkipFails(t *testing.T) {
	m := []expectation{{pkg, "TestA"}}
	in := stream(ev("skip", pkg, ""))
	code, out := run(m, in)
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "PKG-SKIP") {
		t.Fatalf("want PKG-SKIP, got:\n%s", out)
	}
}

func TestPackageMissingFails(t *testing.T) {
	m := []expectation{{"example.com/never/built", "TestA"}}
	in := stream(
		ev("run", pkg, "TestB"),
		ev("pass", pkg, "TestB"),
	)
	code, out := run(m, in)
	if code != 1 || !strings.Contains(out, "PKG-MISSING") {
		t.Fatalf("want exit 1 with PKG-MISSING, got %d\n%s", code, out)
	}
}

func TestZeroTestsFails(t *testing.T) {
	// Package passed but no test-level run events (e.g. -run matched nothing).
	m := []expectation{{pkg, "TestA"}}
	in := stream(ev("pass", pkg, ""))
	if code, out := run(m, in); code != 1 || !strings.Contains(out, "ZERO-TESTS") {
		t.Fatalf("want exit 1 with ZERO-TESTS, got %d\n%s", code, out)
	}
}

func TestManifestParse(t *testing.T) {
	in := "# a comment\n\n" + pkg + " TestD09\n" + pkg + " TestD09/G07\n"
	got, err := readManifest(strings.NewReader(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d", len(got))
	}
	if got[0].pkg != pkg || got[0].test != "TestD09" {
		t.Fatalf("wrong first entry: %+v", got[0])
	}
	if got[1].test != "TestD09/G07" {
		t.Fatalf("wrong second entry: %+v", got[1])
	}
}

func TestManifestParseError(t *testing.T) {
	if _, err := readManifest(strings.NewReader("only-one-field\n")); err == nil {
		t.Fatal("want error for malformed line")
	}
}

func TestManifestDuplicateRejected(t *testing.T) {
	in := pkg + " TestA\n" + pkg + " TestA\n"
	_, err := readManifest(strings.NewReader(in))
	if err == nil {
		t.Fatal("want error for duplicate manifest entry")
	}
	if !strings.Contains(err.Error(), "duplicate") || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("want duplicate error with line number, got: %v", err)
	}
}

func TestCLIDuplicateManifestRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.txt")
	if err := os.WriteFile(path, []byte(pkg+" TestA\n"+pkg+" TestA\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-manifest", path}, strings.NewReader(""), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("want exit 2 for duplicate manifest, got %d\n%s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "duplicate") {
		t.Fatalf("want duplicate error, got:\n%s", stderr.String())
	}
}

func TestUnexpectedPackageFailureReported(t *testing.T) {
	other := "example.com/proj/server/domain/02-vod"
	m := []expectation{{pkg, "TestA"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("pass", pkg, "TestA"),
		ev("fail", other, ""), // build failure in a package not in the manifest
	)
	code, out := run(m, in)
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "UNEXPECTED-PKG-FAIL") || !strings.Contains(out, other) {
		t.Fatalf("want UNEXPECTED-PKG-FAIL, got:\n%s", out)
	}
}

func TestUnexpectedTestFailureReported(t *testing.T) {
	other := "example.com/proj/server/domain/02-vod"
	m := []expectation{{pkg, "TestA"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("pass", pkg, "TestA"),
		ev("run", other, "TestB"),
		ev("fail", other, "TestB"),
		ev("fail", other, ""),
	)
	code, out := run(m, in)
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "UNEXPECTED-FAIL") || !strings.Contains(out, "UNEXPECTED-PKG-FAIL") {
		t.Fatalf("want UNEXPECTED-FAIL and UNEXPECTED-PKG-FAIL, got:\n%s", out)
	}
}

func TestUnexpectedPassingPackageIgnored(t *testing.T) {
	other := "example.com/proj/server/domain/02-vod"
	m := []expectation{{pkg, "TestA"}}
	in := stream(
		ev("run", pkg, "TestA"),
		ev("pass", pkg, "TestA"),
		ev("run", other, "TestB"),
		ev("pass", other, "TestB"),
		ev("pass", other, ""),
	)
	if code, out := run(m, in); code != 0 {
		t.Fatalf("want exit 0 for passing non-manifest package, got %d\n%s", code, out)
	}
}

func TestParentOf(t *testing.T) {
	if p, ok := parentOf("TestD09/G07"); !ok || p != "TestD09" {
		t.Fatalf("parentOf(TestD09/G07) = %q,%v", p, ok)
	}
	if p, ok := parentOf("TestD09/G07/H01"); !ok || p != "TestD09/G07" {
		t.Fatalf("parentOf(TestD09/G07/H01) = %q,%v", p, ok)
	}
	if _, ok := parentOf("TestD09"); ok {
		t.Fatal("parentOf(TestD09) should report no parent")
	}
}
