package vgcoverage

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// RunCLI is the command-line entry point of the checker. It is exposed as a
// function (rather than a main package) so the single-directory integration
// package stays importable and testable; a thin main elsewhere can call it
// directly. Exit codes mirror scripts/checkgojson: 0 all covered/excluded,
// 1 any uncovered row or anti-empty-run failure, 2 usage or parse error.
//
// Flags:
//
//	-trace FILE    override the transcribed V matrix with an explicit trace.tsv
//	               (default: the 872-row transcription in inventory.go)
//	-cases FILE    override the transcribed G matrix with an explicit cases.tsv
//	               (default: the 129-row transcription in inventory.go)
//	-exclude FILE  exclusion manifest `<test>\t<negative-test>` (optional)
//	-input FILE    go test -json output; "-" or empty reads stdin
func RunCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("vgcoverage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tracePath := fs.String("trace", "", "trace.tsv path; empty uses the transcribed V matrix")
	casesPath := fs.String("cases", "", "cases.tsv path; empty uses the transcribed G matrix")
	excludePath := fs.String("exclude", "", "exclusion manifest `<test>\\t<negative-test>` per line")
	inputPath := fs.String("input", "-", "go test -json output; \"-\" or empty reads stdin")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: vgcoverage [-trace f] [-cases f] [-exclude f] [-input json-file]\n")
		fmt.Fprintln(stderr, "Verifies every V/G disposition-matrix row ran+passed or is explicitly excluded with a passed negative test.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}

	matrix, err := loadMatrix(*tracePath, *casesPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	exclusions := map[string]string{}
	if *excludePath != "" {
		ex, err := loadExclusions(*excludePath, matrix)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		for _, e := range ex {
			exclusions[e.Test] = e.NegativeTest
		}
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

	rep, err := Check(matrix, exclusions, in)
	if err != nil {
		fmt.Fprintf(stderr, "error: reading go test -json: %v\n", err)
		return 2
	}
	printReport(rep, stdout)
	if rep.OK() {
		fmt.Fprintln(stdout, "ok: every V/G row is covered or explicitly excluded with a passed negative test")
		return 0
	}
	return 1
}

// loadMatrix builds the V/G matrix from the transcription, optionally
// overriding the V or G side with an explicit file.
func loadMatrix(tracePath, casesPath string) ([]Entry, error) {
	v := DefaultV()
	if tracePath != "" {
		b, err := os.ReadFile(tracePath)
		if err != nil {
			return nil, err
		}
		v, err = ParseTrace(strings.NewReader(string(b)))
		if err != nil {
			return nil, fmt.Errorf("trace: %w", err)
		}
	}
	g := DefaultG()
	if casesPath != "" {
		b, err := os.ReadFile(casesPath)
		if err != nil {
			return nil, err
		}
		g, err = ParseCases(strings.NewReader(string(b)))
		if err != nil {
			return nil, fmt.Errorf("cases: %w", err)
		}
	}
	out := make([]Entry, 0, len(v)+len(g))
	out = append(out, v...)
	out = append(out, g...)
	return out, nil
}

func loadExclusions(path string, matrix []Entry) ([]Exclusion, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseExclusions(f, matrix)
}

func printReport(rep Report, w io.Writer) {
	for _, u := range rep.Uncovered {
		fmt.Fprintf(w, "UNCOVERED  %-5s %-18s %s  (%s)\n", u.Entry.Kind, u.Entry.ID, u.Entry.Test, u.Reason)
	}
	if rep.ZeroTests {
		fmt.Fprintln(w, "ZERO-TESTS  no test-level run events in the go test -json stream")
	}
	for _, name := range rep.UnexpectedFails {
		fmt.Fprintf(w, "UNEXPECTED-FAIL %s  (test failed but not in the V/G matrix)\n", name)
	}
	for _, pkg := range rep.UnexpectedPkgFail {
		fmt.Fprintf(w, "UNEXPECTED-PKG-FAIL %s  (package failed but not in the V/G matrix)\n", pkg)
	}
	fmt.Fprintf(w, "\nsummary: total=%d covered=%d excluded=%d uncovered=%d zero-tests=%v unexpected-fails=%d unexpected-pkg-fails=%d\n",
		rep.Total, rep.Covered, rep.Excluded, len(rep.Uncovered), rep.ZeroTests, len(rep.UnexpectedFails), len(rep.UnexpectedPkgFail))
	if len(rep.Uncovered) > 0 {
		ids := make([]string, 0, len(rep.Uncovered))
		for _, u := range rep.Uncovered {
			ids = append(ids, u.Entry.Test)
		}
		fmt.Fprintf(w, "uncovered=%s\n", strings.Join(ids, ","))
	}
}
