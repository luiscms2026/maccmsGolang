// Package vgcoverage implements the Q99 V872/G129 disposition matrix checker.
//
// The full-acceptance gate (Q99 in docs/issues.md) requires every V row in
// docs/reference/raw/trace.tsv and every G row in docs/reference/raw/cases.tsv
// to have an explicit disposition: either its mapped test (TestDxx/Vxxxxx or
// TestDxx/Gxx) ran and passed in a `go test -json` stream, or the row is
// explicitly excluded and a designated negative test also ran and passed.
//
// The matrix universe is transcribed into Go source (see inventory.go) so the
// checker is self-contained in a network-isolated container. It reuses the
// anti-empty-run semantics of scripts/checkgojson: a skipped test, zero
// test-level run events, a parent test running without its expected subtest,
// and "untested recorded as excluded" (an exclusion whose negative test never
// ran and passed) are all failures. The checker only matches test full names,
// never package paths, because the V/G identifiers carry no package and the
// domain entry tests (TestD01..TestD18) are distributed across several
// integration packages.
//
// This package is a component, not the whole-site Q99 acceptance (组件不等于整站):
// it owns only the disposition mechanics and the baseline evidence. Route/menu/
// HTTP wiring, the actual TestD01..TestD18 implementations and cross-node
// behaviour stay with the integrator.
package vgcoverage

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Kind is the disposition-matrix row kind.
type Kind string

const (
	// KindV is a trace.tsv row (V identifier, e.g. V03332).
	KindV Kind = "V"
	// KindG is a cases.tsv row (G identifier, e.g. G01).
	KindG Kind = "G"
)

// Entry is one V or G disposition-matrix row.
type Entry struct {
	Kind   Kind   // KindV or KindG
	ID     string // short identifier: "V03332" or "G01"
	Domain string // two-digit acceptance domain: "14" or "01"
	Test   string // full expected test name: "TestD14/V03332" or "TestD01/G01"
}

// ParseTrace parses trace.tsv content (the V matrix). It expects a header row
// followed by tab-separated rows whose first three columns are the V ID, the
// two-digit domain, and the future subtest name (TestDxx/Vxxxxx). Every V ID
// must be unique and the subtest name must be consistent with domain + ID.
func ParseTrace(r io.Reader) ([]Entry, error) {
	return parseTSV(r, 3, "trace.tsv", func(cols []string) (Entry, error) {
		id, dom, sub := cols[0], cols[1], cols[2]
		if !isVID(id) {
			return Entry{}, fmt.Errorf("row: invalid V identifier %q", id)
		}
		if !isDomain(dom) {
			return Entry{}, fmt.Errorf("row %s: invalid domain %q", id, dom)
		}
		want := "TestD" + dom + "/" + id
		if sub != want {
			return Entry{}, fmt.Errorf("row %s: subtest %q inconsistent with domain %q and id (want %q)", id, sub, dom, want)
		}
		return Entry{Kind: KindV, ID: id, Domain: dom, Test: sub}, nil
	})
}

// ParseCases parses cases.tsv content (the G matrix). It expects a header row
// followed by tab-separated rows whose first two columns are the two-digit
// domain and the future subtest name (TestDxx/Gxx). Every G test name must be
// unique and consistent with its domain.
func ParseCases(r io.Reader) ([]Entry, error) {
	return parseTSV(r, 2, "cases.tsv", func(cols []string) (Entry, error) {
		dom, sub := cols[0], cols[1]
		if !isDomain(dom) {
			return Entry{}, fmt.Errorf("row: invalid domain %q", dom)
		}
		id, ok := gIDOf(sub)
		if !ok {
			return Entry{}, fmt.Errorf("row: invalid subtest %q (want TestDxx/Gxx)", sub)
		}
		want := "TestD" + dom + "/" + id
		if sub != want {
			return Entry{}, fmt.Errorf("row: subtest %q inconsistent with domain %q (want %q)", sub, dom, want)
		}
		return Entry{Kind: KindG, ID: id, Domain: dom, Test: sub}, nil
	})
}

// parseTSV drives the common header + tab-separated row parsing and enforces
// uniqueness of the full test name across the returned entries. minCols is the
// minimum number of tab-separated columns a row must carry; extra columns are
// ignored so the parser tolerates the full source schema without hard-coding
// its width.
func parseTSV(r io.Reader, minCols int, name string, row func([]string) (Entry, error)) ([]Entry, error) {
	var out []Entry
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if n == 1 {
			// Header row; tolerate an optional UTF-8 BOM.
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < minCols {
			return nil, fmt.Errorf("%s line %d: want at least %d tab-separated columns, got %d", name, n, minCols, len(cols))
		}
		e, err := row(cols)
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %v", name, n, err)
		}
		if seen[e.Test] {
			return nil, fmt.Errorf("%s line %d: duplicate test name %s", name, n, e.Test)
		}
		seen[e.Test] = true
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	return out, nil
}

func isVID(s string) bool {
	if len(s) < 2 || s[0] != 'V' {
		return false
	}
	for _, c := range s[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func isDomain(s string) bool {
	if len(s) != 2 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// gIDOf returns the G identifier ("G01") for a "TestDxx/Gyy" test name.
func gIDOf(test string) (string, bool) {
	i := strings.LastIndex(test, "/")
	if i <= 0 || i == len(test)-1 {
		return "", false
	}
	prefix, id := test[:i], test[i+1:]
	if !strings.HasPrefix(prefix, "TestD") || !isDomain(strings.TrimPrefix(prefix, "TestD")) {
		return "", false
	}
	if len(id) < 2 || id[0] != 'G' {
		return "", false
	}
	for _, c := range id[1:] {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return id, true
}

// Exclusion is one explicit disposition: an excluded matrix test name paired
// with the designated negative test that proves the exclusion.
type Exclusion struct {
	Test         string // excluded matrix test name (TestDxx/Vxxxxx or TestDxx/Gxx)
	NegativeTest string // designated negative test full name
}

// ParseExclusions parses an exclusion manifest. Each line is
// `<excluded-test-name>\t<negative-test-name>`. Blank lines and lines starting
// with '#' are ignored. Duplicate entries are rejected. The excluded test name
// must exist in the provided matrix so that a phantom exclusion cannot hide an
// untested row.
func ParseExclusions(r io.Reader, matrix []Entry) ([]Exclusion, error) {
	byTest := make(map[string]Entry, len(matrix))
	for _, e := range matrix {
		byTest[e.Test] = e
	}
	var out []Exclusion
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != 2 || strings.TrimSpace(cols[0]) == "" || strings.TrimSpace(cols[1]) == "" {
			return nil, fmt.Errorf("line %d: want two fields `<excluded-test> <negative-test>`, got %d: %q", n, len(cols), line)
		}
		test, neg := strings.TrimSpace(cols[0]), strings.TrimSpace(cols[1])
		if _, ok := byTest[test]; !ok {
			return nil, fmt.Errorf("line %d: excluded test %q is not a known V/G matrix test", n, test)
		}
		if seen[test] {
			return nil, fmt.Errorf("line %d: duplicate exclusion for %s", n, test)
		}
		seen[test] = true
		out = append(out, Exclusion{Test: test, NegativeTest: neg})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// event is a single line of `go test -json` output. Test is empty for
// package-level events.
type event struct {
	Action  string
	Package string
	Test    string
}

// testState aggregates run/pass/skip/fail events for one test full name across
// all packages. Package is deliberately ignored because V/G identifiers carry
// no package path and domain entry tests are distributed across packages.
type testState struct {
	ran     bool
	passed  bool
	skipped bool
	failed  bool
}

// status classifies a test name into a single terminal outcome.
type status int

const (
	statusPassed status = iota
	statusSkip
	statusFail
	statusIncomplete // ran but no pass/skip/fail event
	statusParentOnly // never ran, but its parent test ran
	statusMissing    // never ran and its parent did not run either
)

// eventSet holds the aggregated go test -json observations.
type eventSet struct {
	tests    map[string]*testState
	ranCount int
	pkgFail  map[string]bool
}

func newEventSet(in io.Reader) (*eventSet, error) {
	es := &eventSet{tests: map[string]*testState{}, pkgFail: map[string]bool{}}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // non-JSON line, skip like checkgojson warns
		}
		if ev.Package == "" {
			continue
		}
		if ev.Test == "" {
			if ev.Action == "fail" {
				es.pkgFail[ev.Package] = true
			}
			continue
		}
		st := es.tests[ev.Test]
		if st == nil {
			st = &testState{}
			es.tests[ev.Test] = st
		}
		switch ev.Action {
		case "run":
			st.ran = true
			es.ranCount++
		case "pass":
			st.passed = true
		case "skip":
			st.skipped = true
		case "fail":
			st.failed = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return es, nil
}

func (es *eventSet) status(test string) status {
	st := es.tests[test]
	if st == nil || !st.ran {
		if parent, ok := parentOf(test); ok && es.tests[parent] != nil && es.tests[parent].ran {
			return statusParentOnly
		}
		return statusMissing
	}
	switch {
	case st.failed:
		return statusFail
	case st.skipped:
		return statusSkip
	case st.passed:
		return statusPassed
	default:
		return statusIncomplete
	}
}

func parentOf(test string) (string, bool) {
	i := strings.LastIndex(test, "/")
	if i <= 0 {
		return "", false
	}
	return test[:i], true
}

// Uncovered is a matrix row that has no valid disposition.
type Uncovered struct {
	Entry  Entry
	Reason string
}

// Report is the result of checking a disposition matrix against a go test
// -json stream.
type Report struct {
	Total             int
	Covered           int
	Excluded          int
	Uncovered         []Uncovered
	ZeroTests         bool
	UnexpectedFails   []string // test-level failures outside the matrix
	UnexpectedPkgFail []string // package-level failures (e.g. build errors)
}

// OK reports whether the matrix check passed: every row covered or validly
// excluded, no anti-empty-run failure, and no unexpected failures.
func (r Report) OK() bool {
	return len(r.Uncovered) == 0 && !r.ZeroTests && len(r.UnexpectedFails) == 0 && len(r.UnexpectedPkgFail) == 0
}

// Check verifies every matrix entry against the go test -json stream. Each
// entry is covered when its test ran and passed, or excluded when it appears in
// the exclusion list and its designated negative test ran and passed. Any other
// outcome is an uncovered row.
func Check(matrix []Entry, exclusions map[string]string, events io.Reader) (Report, error) {
	es, err := newEventSet(events)
	if err != nil {
		return Report{}, err
	}

	rep := Report{Total: len(matrix), ZeroTests: es.ranCount == 0}

	known := map[string]bool{}
	for _, e := range matrix {
		known[e.Test] = true
		if neg, ok := exclusions[e.Test]; ok {
			known[neg] = true
		}
	}

	for _, e := range matrix {
		st := es.status(e.Test)
		if st == statusPassed {
			rep.Covered++
			continue
		}
		if neg, ok := exclusions[e.Test]; ok {
			switch es.status(neg) {
			case statusPassed:
				rep.Excluded++
			case statusSkip:
				rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "excluded-negative-skip: " + neg})
			case statusFail:
				rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "excluded-negative-fail: " + neg})
			case statusIncomplete:
				rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "excluded-negative-incomplete: " + neg})
			case statusParentOnly:
				rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "excluded-negative-parent-only: " + neg})
			case statusMissing:
				rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "untested-as-excluded (negative test never ran): " + neg})
			}
			continue
		}
		switch st {
		case statusSkip:
			rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "skip"})
		case statusFail:
			rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "fail"})
		case statusIncomplete:
			rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "incomplete"})
		case statusParentOnly:
			rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "parent-only"})
		case statusMissing:
			rep.Uncovered = append(rep.Uncovered, Uncovered{Entry: e, Reason: "missing"})
		}
	}

	// Failures outside the matrix are still real go test failures and must not
	// be silently ignored (same rule as checkgojson's UNEXPECTED-FAIL).
	var testFails, pkgFails []string
	for name, st := range es.tests {
		if st.failed && !known[name] {
			testFails = append(testFails, name)
		}
	}
	sort.Strings(testFails)
	for pkg := range es.pkgFail {
		pkgFails = append(pkgFails, pkg)
	}
	sort.Strings(pkgFails)
	rep.UnexpectedFails = testFails
	rep.UnexpectedPkgFail = pkgFails

	sort.Slice(rep.Uncovered, func(i, j int) bool { return rep.Uncovered[i].Entry.Test < rep.Uncovered[j].Entry.Test })
	return rep, nil
}
