// Command checkgojson verifies that a `go test -json` stream actually ran and
// passed every test case listed in a manifest.
//
// `go test -run ...` can exit 0 even when no test matched the filter, so the
// project requires comparing the run/pass/skip/fail events against the expected
// list and failing on: missing test cases, skipped tests, failed tests, a parent
// test running without its expected subtests ("only parent ran"), zero tests
// running at all, or a test that ran but never reached a terminal state.
//
// Manifest format: one `<package-path> <test-full-name>` pair per line, where
// the test name may include subtests separated by "/" (e.g. `TestD09/G07`).
// Blank lines and lines starting with '#' are ignored.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// event is a single line of `go test -json` output. Test is empty for
// package-level events (start/pass/fail/skip of a package).
type event struct {
	Action  string
	Package string
	Test    string
}

// expectation is one expected test case: package path plus the full test name.
type expectation struct {
	pkg  string
	test string
}

// result records what happened to a single (package, test) pair.
type result struct {
	ran     bool
	passed  bool
	skipped bool
	failed  bool
}

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("checkgojson", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "path to manifest file (`<package> <test>` per line)")
	inputPath := fs.String("input", "-", "path to `go test -json` output; \"-\" or empty reads stdin")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: checkgojson -manifest <file> [-input <json-file>]\n")
		fmt.Fprintln(stderr, "Verifies every expected test case ran and passed in a go test -json stream.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" && fs.NArg() >= 1 {
		*manifestPath = fs.Arg(0)
	}
	if *manifestPath == "" {
		fmt.Fprintln(stderr, "error: -manifest is required")
		fs.Usage()
		return 2
	}

	manifest, err := readManifestFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: reading manifest: %v\n", err)
		return 2
	}
	if len(manifest) == 0 {
		fmt.Fprintf(stderr, "error: manifest %q has no expected tests\n", *manifestPath)
		return 2
	}

	in := stdin
	if *inputPath != "" && *inputPath != "-" {
		f, err := os.Open(*inputPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: opening input: %v\n", err)
			return 2
		}
		defer f.Close()
		in = f
	}

	return verify(manifest, in, stdout, stderr)
}

// verify consumes a go test -json stream and reports, for every expected test,
// whether it ran and passed. It returns 0 when every expected test passed, 1 on
// any verification problem, and 2 on input errors.
func verify(manifest []expectation, in io.Reader, stdout, stderr io.Writer) int {
	results := map[string]*result{}
	pkgSeen := map[string]bool{}
	pkgSkipped := map[string]bool{}
	pkgFailed := map[string]bool{}

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			fmt.Fprintf(stderr, "warning: line %d is not a JSON event, skipping: %v\n", lineNo, err)
			continue
		}
		if ev.Package == "" {
			continue
		}
		pkgSeen[ev.Package] = true
		if ev.Test == "" {
			switch ev.Action {
			case "skip":
				pkgSkipped[ev.Package] = true
			case "fail":
				pkgFailed[ev.Package] = true
			}
			continue
		}
		key := ev.Package + "\x00" + ev.Test
		r := results[key]
		if r == nil {
			r = &result{}
			results[key] = r
		}
		switch ev.Action {
		case "run":
			r.ran = true
		case "pass":
			r.passed = true
		case "skip":
			r.skipped = true
		case "fail":
			r.failed = true
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintf(stderr, "error: reading input: %v\n", err)
		return 2
	}

	ranCount := 0
	for _, r := range results {
		if r.ran {
			ranCount++
		}
	}

	problems := 0
	passed := 0

	ordered := append([]expectation(nil), manifest...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].pkg != ordered[j].pkg {
			return ordered[i].pkg < ordered[j].pkg
		}
		return ordered[i].test < ordered[j].test
	})

	manifestTests := map[string]bool{}
	manifestPkgs := map[string]bool{}
	for _, m := range manifest {
		manifestTests[m.pkg+"\x00"+m.test] = true
		manifestPkgs[m.pkg] = true
	}

	for _, m := range ordered {
		r := results[m.pkg+"\x00"+m.test]
		if r == nil || !r.ran {
			problems++
			if parent, ok := parentOf(m.test); ok {
				if pr := results[m.pkg+"\x00"+parent]; pr != nil && pr.ran {
					fmt.Fprintf(stdout, "MISSING   %s %s  (parent %s ran, subtest never ran)\n", m.pkg, m.test, parent)
					continue
				}
			}
			fmt.Fprintf(stdout, "MISSING   %s %s  (no run event)\n", m.pkg, m.test)
			continue
		}
		switch {
		case r.skipped:
			problems++
			fmt.Fprintf(stdout, "SKIP      %s %s\n", m.pkg, m.test)
		case r.failed:
			problems++
			fmt.Fprintf(stdout, "FAIL      %s %s\n", m.pkg, m.test)
		case r.passed:
			passed++
			fmt.Fprintf(stdout, "PASS      %s %s\n", m.pkg, m.test)
		default:
			problems++
			fmt.Fprintf(stdout, "INCOMPLETE %s %s  (ran, no pass/fail/skip event)\n", m.pkg, m.test)
		}
	}

	reported := map[string]bool{}
	for _, m := range ordered {
		if reported[m.pkg] {
			continue
		}
		reported[m.pkg] = true
		if !pkgSeen[m.pkg] {
			problems++
			fmt.Fprintf(stdout, "PKG-MISSING %s  (no events for package)\n", m.pkg)
			continue
		}
		if pkgSkipped[m.pkg] {
			problems++
			fmt.Fprintf(stdout, "PKG-SKIP    %s  (package skipped)\n", m.pkg)
		}
		if pkgFailed[m.pkg] {
			problems++
			fmt.Fprintf(stdout, "PKG-FAIL    %s  (package failed)\n", m.pkg)
		}
	}

	// Failures outside the manifest are real `go test` failures too. A package
	// that fails to build, or a test in a package not listed in the manifest,
	// must not be silently ignored just because it was not expected.
	for _, key := range sortedResultKeys(results) {
		if manifestTests[key] {
			continue
		}
		if results[key].failed {
			pkgName, testName := splitResultKey(key)
			problems++
			fmt.Fprintf(stdout, "UNEXPECTED-FAIL %s %s  (test failed but not in manifest)\n", pkgName, testName)
		}
	}

	pkgs := make([]string, 0, len(pkgSeen))
	for p := range pkgSeen {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, p := range pkgs {
		if manifestPkgs[p] {
			continue
		}
		if pkgFailed[p] {
			problems++
			fmt.Fprintf(stdout, "UNEXPECTED-PKG-FAIL %s  (package failed but not in manifest)\n", p)
		}
	}

	if ranCount == 0 {
		problems++
		fmt.Fprintln(stdout, "ZERO-TESTS  no test-level run events in the go test -json stream")
	}

	fmt.Fprintf(stdout, "\nsummary: expected=%d passed=%d problems=%d (distinct test events ran=%d)\n",
		len(manifest), passed, problems, ranCount)
	if problems > 0 {
		return 1
	}
	fmt.Fprintln(stdout, "ok: all expected test cases ran and passed")
	return 0
}

// sortedResultKeys returns the keys of m in sorted order for deterministic output.
func sortedResultKeys(m map[string]*result) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// splitResultKey splits a "<pkg>\x00<test>" result key back into its parts.
func splitResultKey(key string) (pkg, test string) {
	if i := strings.IndexByte(key, 0); i >= 0 {
		return key[:i], key[i+1:]
	}
	return key, ""
}

// parentOf returns the immediate parent test name of a subtest path
// (e.g. "TestD09" for "TestD09/G07"), or false when test has no parent.
func parentOf(test string) (string, bool) {
	i := strings.LastIndex(test, "/")
	if i <= 0 {
		return "", false
	}
	return test[:i], true
}

func readManifestFile(path string) ([]expectation, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readManifest(f)
}

func readManifest(r io.Reader) ([]expectation, error) {
	var out []expectation
	seen := map[string]int{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, fmt.Errorf("line %d: want two fields `<package> <test>`, got %d: %q", n, len(f), line)
		}
		key := f[0] + "\x00" + f[1]
		if prev, ok := seen[key]; ok {
			return nil, fmt.Errorf("line %d: duplicate manifest entry %s %s (first seen on line %d)", n, f[0], f[1], prev)
		}
		seen[key] = n
		out = append(out, expectation{pkg: f[0], test: f[1]})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
