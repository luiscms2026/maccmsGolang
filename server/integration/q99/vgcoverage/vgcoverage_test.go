package vgcoverage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// ev returns one `go test -json` line. Empty test means package-level.
func ev(action, test string) string {
	b, _ := json.Marshal(map[string]string{"Action": action, "Package": "example.com/server/integration/x", "Test": test})
	return string(b)
}

func stream(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

func runPass(test string) []string {
	if parent, ok := parentOf(test); ok {
		return []string{ev("run", parent), ev("run", test), ev("pass", test), ev("pass", parent)}
	}
	return []string{ev("run", test), ev("pass", test)}
}

func check(entries []Entry, exclusions map[string]string, lines ...string) (Report, error) {
	return Check(entries, exclusions, strings.NewReader(stream(lines...)))
}

func sampleMatrix() []Entry {
	return []Entry{
		{Kind: KindV, ID: "V03332", Domain: "14", Test: "TestD14/V03332"},
		{Kind: KindG, ID: "G01", Domain: "01", Test: "TestD01/G01"},
	}
}

// TestDefaultMatrixCounts pins the transcription: 872 V + 129 G = 1001 rows.
// A transcription that drops an item fails here, never silent.
func TestDefaultMatrixCounts(t *testing.T) {
	m := DefaultMatrix()
	var v, g int
	for _, e := range m {
		switch e.Kind {
		case KindV:
			v++
		case KindG:
			g++
		}
	}
	if v != 872 {
		t.Fatalf("want 872 V rows, got %d", v)
	}
	if g != 129 {
		t.Fatalf("want 129 G rows, got %d", g)
	}
	if len(m) != 872+129 {
		t.Fatalf("want %d total rows, got %d", 872+129, len(m))
	}
}

// TestDefaultMatrixDomains pins the per-domain spread: every acceptance domain
// 01..18 must have at least one V and one G row (the reference TSVs cover all
// 18 domains). A transcription that silently drops a domain fails here.
func TestDefaultMatrixDomains(t *testing.T) {
	m := DefaultMatrix()
	vDomains := map[string]bool{}
	gDomains := map[string]bool{}
	for _, e := range m {
		switch e.Kind {
		case KindV:
			vDomains[e.Domain] = true
		case KindG:
			gDomains[e.Domain] = true
		}
	}
	for i := 1; i <= 18; i++ {
		d := fmt.Sprintf("%02d", i)
		if !vDomains[d] {
			t.Fatalf("V matrix missing domain %s", d)
		}
		if !gDomains[d] {
			t.Fatalf("G matrix missing domain %s", d)
		}
	}
}

// TestDefaultMatrixSelfConsistent verifies every transcribed row's mapped test
// name is exactly "TestD" + domain + "/" + id, so the two fields cannot drift
// apart from the expected subtest name.
func TestDefaultMatrixSelfConsistent(t *testing.T) {
	for _, e := range DefaultMatrix() {
		want := "TestD" + e.Domain + "/" + e.ID
		if e.Test != want {
			t.Fatalf("%s/%s: test name %q != derived %q", e.Kind, e.ID, e.Test, want)
		}
	}
}

// TestDefaultMatrixNoDuplicateTests verifies every mapped test name is unique
// (the checker matches on full test names, so a duplicate would corrupt the
// set-difference accounting).
func TestDefaultMatrixNoDuplicateTests(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range DefaultMatrix() {
		if seen[e.Test] {
			t.Fatalf("duplicate test name %s", e.Test)
		}
		seen[e.Test] = true
	}
}

// TestDefaultMatrixAllUncoveredOnEmpty is the full-scale negative probe: with
// an empty go test -json stream the checker reports every V872/G129 row as
// uncovered and sets ZeroTests.
func TestDefaultMatrixAllUncoveredOnEmpty(t *testing.T) {
	m := DefaultMatrix()
	rep, err := Check(m, nil, strings.NewReader(""))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK on empty stream")
	}
	if rep.Total != 872+129 || len(rep.Uncovered) != 872+129 {
		t.Fatalf("want %d total/uncovered, got total=%d uncovered=%d", 872+129, rep.Total, len(rep.Uncovered))
	}
	if !rep.ZeroTests {
		t.Fatal("want ZeroTests set")
	}
	if rep.Covered != 0 || rep.Excluded != 0 {
		t.Fatalf("want 0 covered/excluded, got %d/%d", rep.Covered, rep.Excluded)
	}
}

// TestDefaultMatrixSyntheticFullCoveragePasses is the full-scale positive
// probe: a synthetic stream where every one of the 872 V and 129 G rows ran and
// passed makes the checker pass.
func TestDefaultMatrixSyntheticFullCoveragePasses(t *testing.T) {
	m := DefaultMatrix()
	var lines []string
	for _, e := range m {
		lines = append(lines, runPass(e.Test)...)
	}
	rep, err := Check(m, nil, strings.NewReader(stream(lines...)))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("want OK, got uncovered=%d zero=%v", len(rep.Uncovered), rep.ZeroTests)
	}
	if rep.Covered != 872+129 {
		t.Fatalf("want %d covered, got %d", 872+129, rep.Covered)
	}
}

func TestParseTraceSynthetic(t *testing.T) {
	in := "基准ID\t验收域\t未来子测试\nV03332\t14\tTestD14/V03332\nV03373\t14\tTestD14/V03373\n"
	got, err := ParseTrace(strings.NewReader(in))
	if err != nil {
		t.Fatalf("ParseTrace: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d", len(got))
	}
	if got[0].Kind != KindV || got[0].ID != "V03332" || got[0].Test != "TestD14/V03332" || got[0].Domain != "14" {
		t.Fatalf("wrong first entry: %+v", got[0])
	}
}

func TestParseCasesSynthetic(t *testing.T) {
	in := "域\t未来子测试\n01\tTestD01/G01\n07\tTestD07/G10\n"
	got, err := ParseCases(strings.NewReader(in))
	if err != nil {
		t.Fatalf("ParseCases: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d", len(got))
	}
	if got[1].Kind != KindG || got[1].ID != "G10" || got[1].Test != "TestD07/G10" || got[1].Domain != "07" {
		t.Fatalf("wrong second entry: %+v", got[1])
	}
}

func TestParseTraceRejectsInconsistentSubtest(t *testing.T) {
	in := "基准ID\t验收域\t未来子测试\nV03332\t14\tTestD15/V03332\n"
	if _, err := ParseTrace(strings.NewReader(in)); err == nil {
		t.Fatal("want error for inconsistent subtest/domain")
	}
}

// TestFullCoveragePasses is the positive case: every row covered by run+pass.
func TestFullCoveragePasses(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	lines = append(lines, runPass(m[1].Test)...)
	rep, err := check(m, nil, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("want OK, got uncovered=%+v zero=%v", rep.Uncovered, rep.ZeroTests)
	}
	if rep.Covered != 2 {
		t.Fatalf("want 2 covered, got %d", rep.Covered)
	}
}

// TestExclusionWithNegativePasses is the positive exclusion case: an excluded
// row whose designated negative test ran and passed.
func TestExclusionWithNegativePasses(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	// G01 is excluded with negative test TestD01/G01Excluded that passed.
	lines = append(lines, runPass("TestD01/G01Excluded")...)
	ex := map[string]string{m[1].Test: "TestD01/G01Excluded"}
	rep, err := check(m, ex, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("want OK, got uncovered=%+v", rep.Uncovered)
	}
	if rep.Covered != 1 || rep.Excluded != 1 {
		t.Fatalf("want 1 covered + 1 excluded, got %d+%d", rep.Covered, rep.Excluded)
	}
}

// TestMissingFails is the negative "漏项" case: a row with no run event and no
// exclusion.
func TestMissingFails(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	rep, err := check(m, nil, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for missing row")
	}
	if len(rep.Uncovered) != 1 || rep.Uncovered[0].Reason != "missing" || rep.Uncovered[0].Entry.Test != m[1].Test {
		t.Fatalf("want missing %s, got %+v", m[1].Test, rep.Uncovered)
	}
}

// TestSkipFails is the negative skip case.
func TestSkipFails(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	lines = append(lines, ev("run", "TestD01"), ev("run", m[1].Test), ev("skip", m[1].Test), ev("pass", "TestD01"))
	rep, err := check(m, nil, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for skip")
	}
	if len(rep.Uncovered) != 1 || rep.Uncovered[0].Reason != "skip" {
		t.Fatalf("want skip, got %+v", rep.Uncovered)
	}
}

// TestZeroTestsFails is the negative "零用例" case: no test-level run events.
func TestZeroTestsFails(t *testing.T) {
	m := sampleMatrix()
	rep, err := check(m, nil, ev("pass", "")) // package passed, zero test events
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for zero tests")
	}
	if !rep.ZeroTests {
		t.Fatal("want ZeroTests flag set")
	}
}

// TestParentOnlyFails is the negative "只跑父测试" case: parent ran and passed
// but the subtest never ran.
func TestParentOnlyFails(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	// Parent TestD01 runs and passes, but TestD01/G01 never runs.
	lines = append(lines, ev("run", "TestD01"), ev("pass", "TestD01"))
	rep, err := check(m, nil, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for parent-only")
	}
	if len(rep.Uncovered) != 1 || rep.Uncovered[0].Reason != "parent-only" {
		t.Fatalf("want parent-only, got %+v", rep.Uncovered)
	}
}

// TestUntestedAsExcludedFails is the negative "未测记为排除" case: an exclusion
// whose designated negative test never ran.
func TestUntestedAsExcludedFails(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	ex := map[string]string{m[1].Test: "TestD01/G01Excluded"}
	rep, err := check(m, ex, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for untested-as-excluded")
	}
	if len(rep.Uncovered) != 1 || !strings.Contains(rep.Uncovered[0].Reason, "untested-as-excluded") {
		t.Fatalf("want untested-as-excluded, got %+v", rep.Uncovered)
	}
}

// TestExcludedNegativeSkipFails checks an exclusion whose negative test was
// skipped is still a failure.
func TestExcludedNegativeSkipFails(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	lines = append(lines, ev("run", "TestD01/G01Excluded"), ev("skip", "TestD01/G01Excluded"))
	ex := map[string]string{m[1].Test: "TestD01/G01Excluded"}
	rep, err := check(m, ex, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for excluded-negative-skip")
	}
	if len(rep.Uncovered) != 1 || !strings.Contains(rep.Uncovered[0].Reason, "excluded-negative-skip") {
		t.Fatalf("want excluded-negative-skip, got %+v", rep.Uncovered)
	}
}

// TestUnexpectedFailReported ensures an unrelated failing test is surfaced.
func TestUnexpectedFailReported(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	lines = append(lines, runPass(m[1].Test)...)
	lines = append(lines, ev("run", "TestOther"), ev("fail", "TestOther"), ev("fail", ""))
	rep, err := check(m, nil, lines...)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() {
		t.Fatal("want not OK for unexpected fail")
	}
	if len(rep.UnexpectedFails) != 1 || rep.UnexpectedFails[0] != "TestOther" {
		t.Fatalf("want unexpected fail TestOther, got %+v", rep.UnexpectedFails)
	}
	if len(rep.UnexpectedPkgFail) != 1 {
		t.Fatalf("want one unexpected package fail, got %+v", rep.UnexpectedPkgFail)
	}
}

func TestParseExclusions(t *testing.T) {
	m := sampleMatrix()
	in := "# comment\nTestD01/G01\tTestD01/G01Excluded\n"
	got, err := ParseExclusions(strings.NewReader(in), m)
	if err != nil {
		t.Fatalf("ParseExclusions: %v", err)
	}
	if len(got) != 1 || got[0].Test != "TestD01/G01" || got[0].NegativeTest != "TestD01/G01Excluded" {
		t.Fatalf("wrong exclusion: %+v", got)
	}
}

func TestParseExclusionsRejectsUnknownTest(t *testing.T) {
	m := sampleMatrix()
	in := "TestD99/Nope\tTestD99/NopeExcluded\n"
	if _, err := ParseExclusions(strings.NewReader(in), m); err == nil {
		t.Fatal("want error for unknown excluded test")
	}
}

func TestParseExclusionsRejectsDuplicate(t *testing.T) {
	m := sampleMatrix()
	in := "TestD01/G01\tA\nTestD01/G01\tB\n"
	if _, err := ParseExclusions(strings.NewReader(in), m); err == nil {
		t.Fatal("want error for duplicate exclusion")
	}
}

func TestRunCLIPositive(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	lines = append(lines, runPass(m[1].Test)...)
	// Minimal synthetic trace+cases files matching the matrix.
	trace := "基准ID\t验收域\t未来子测试\nV03332\t14\tTestD14/V03332\n"
	cases := "域\t未来子测试\n01\tTestD01/G01\n"
	dir := t.TempDir()
	tracePath := dir + "/trace.tsv"
	casesPath := dir + "/cases.tsv"
	if err := writeFile(tracePath, trace); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(casesPath, cases); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{"-trace", tracePath, "-cases", casesPath}, strings.NewReader(stream(lines...)), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("want exit 0, got %d\n%s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "ok:") {
		t.Fatalf("want ok in output, got:\n%s", stdout.String())
	}
}

func TestRunCLINegativeReportsUncovered(t *testing.T) {
	m := sampleMatrix()
	var lines []string
	lines = append(lines, runPass(m[0].Test)...)
	trace := "基准ID\t验收域\t未来子测试\nV03332\t14\tTestD14/V03332\n"
	cases := "域\t未来子测试\n01\tTestD01/G01\n"
	dir := t.TempDir()
	tracePath := dir + "/trace.tsv"
	casesPath := dir + "/cases.tsv"
	if err := writeFile(tracePath, trace); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(casesPath, cases); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{"-trace", tracePath, "-cases", casesPath}, strings.NewReader(stream(lines...)), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "UNCOVERED") || !strings.Contains(stdout.String(), "TestD01/G01") {
		t.Fatalf("want uncovered TestD01/G01, got:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "uncovered=TestD01/G01") {
		t.Fatalf("want uncovered id set, got:\n%s", stdout.String())
	}
}

// TestRunCLIDefaultMatrix uses the transcribed full V872/G129 matrix (no
// -trace/-cases override) against an empty stream: exit 1 with total=1001
// uncovered=1001 and zero-tests. This proves the CLI defaults to the full
// transcription and reports the honest not-wired state rather than silently
// passing.
func TestRunCLIDefaultMatrix(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := RunCLI(nil, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "total=1001") || !strings.Contains(stdout.String(), "uncovered=1001") {
		t.Fatalf("want total=1001 uncovered=1001, got:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "ZERO-TESTS") {
		t.Fatalf("want ZERO-TESTS line, got:\n%s", stdout.String())
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
