package prodwiring

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// writeTree builds a temp scan root with the three wiring directories, writes
// the given files (relative slash-separated paths -> content), and returns the
// root. It is the synthetic fixture for the unit tests; no real source tree is
// touched.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range wiringDirs {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir parent %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	return root
}

func findByFile(rep Report, suffix string) []Finding {
	var out []Finding
	for _, f := range rep.Findings {
		if strings.HasSuffix(f.File, suffix) {
			out = append(out, f)
		}
	}
	return out
}

// mkClause builds a clause for the direct classifyClause unit tests; its
// per-rune line map is zero-filled (line attribution is exercised through Scan).
func mkClause(text string) clause {
	return clause{text: text, runeLine: make([]int, utf8.RuneCountInString(text))}
}

// TestScanDetectsMemoryStoreConstruction proves the hard anti-masquerade rule:
// a NewMemoryStore call in a production non-test file is always Uncovered.
func TestScanDetectsMemoryStoreConstruction(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/demo"

var s = demo.NewMemoryStore()
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 1 {
		t.Fatalf("findings = %d, want 1", len(fs))
	}
	f := fs[0]
	if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered || f.Marker != "NewMemoryStore" {
		t.Fatalf("finding = %+v, want memorystore/uncovered/NewMemoryStore", f)
	}
	if rep.DirectInMemory != 1 || len(rep.Unreplaced) != 1 {
		t.Fatalf("DirectInMemory=%d Unreplaced=%d, want 1/1", rep.DirectInMemory, len(rep.Unreplaced))
	}
}

// TestScanDetectsBuiltinNewMemoryStore proves the builtin-new form is detected.
func TestScanDetectsBuiltinNewMemoryStore(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/demo"

var a = new(demo.MemoryStore)
var b = new(MemoryStore)
var c = new(demo.MapIndex)
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 3 {
		t.Fatalf("findings = %d, want 3", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want memorystore/uncovered", f)
		}
		if !strings.HasPrefix(f.Marker, "new(") {
			t.Fatalf("marker = %q, want new(...) form", f.Marker)
		}
	}
	if rep.DirectInMemory != 3 {
		t.Fatalf("DirectInMemory = %d, want 3", rep.DirectInMemory)
	}
}

// TestScanDetectsBuiltinMakeMemoryStore proves the builtin-make form
// (make([]MemoryStore, 0), make(map[string]MemoryStore), make(chan MemoryStore))
// is detected — part of the composite-type fix.
func TestScanDetectsBuiltinMakeMemoryStore(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/demo"

var a = make([]demo.MemoryStore, 0)
var b = make(map[string]demo.MemoryStore)
var c = make(chan demo.MemoryStore)
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 3 {
		t.Fatalf("findings = %d, want 3", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want memorystore/uncovered", f)
		}
		if !strings.HasPrefix(f.Marker, "make(") {
			t.Fatalf("marker = %q, want make(...) form", f.Marker)
		}
	}
	if rep.DirectInMemory != 3 {
		t.Fatalf("DirectInMemory = %d, want 3", rep.DirectInMemory)
	}
}

// TestScanDetectsMemoryStoreTypeReferences proves the direct type-reference
// forms (var decl, pointer conversion, struct field) are detected. Any
// MemoryStore type reference in production wiring is Uncovered.
func TestScanDetectsMemoryStoreTypeReferences(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/demo"

var a demo.MemoryStore
var b = (*demo.MemoryStore)(nil)

type holder struct {
	s *demo.MemoryStore
}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 3 {
		t.Fatalf("findings = %d, want 3 (var decl + conversion + field)", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want memorystore/uncovered", f)
		}
	}
	if rep.DirectInMemory != 3 {
		t.Fatalf("DirectInMemory = %d, want 3", rep.DirectInMemory)
	}
}

// TestScanDetectsCompositeMemoryStoreTypeForms locks the composite-type fix:
// slice, map value, map key, channel, generic index, type alias and defined
// type, and struct-field slice forms must all be detected — never silently
// missed. A bare []MemoryStore / map[string]*MemoryStore / chan MemoryStore /
// demo.List[MemoryStore] / type alias / type named / make([]MemoryStore, 0) is
// a hard masquerade and must be Uncovered.
func TestScanDetectsCompositeMemoryStoreTypeForms(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/demo"

var a []demo.MemoryStore
var b map[string]*demo.MemoryStore
var c = make([]demo.MemoryStore, 0)
var d chan demo.MemoryStore
var e demo.List[demo.MemoryStore]

type alias = demo.MemoryStore
type named demo.MemoryStore

type holder struct {
	stores []*demo.MemoryStore
}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 8 {
		t.Fatalf("findings = %d, want 8 (slice + map + make + chan + generic + alias + defined + field)", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want memorystore/uncovered", f)
		}
	}
	if rep.DirectInMemory != 8 {
		t.Fatalf("DirectInMemory = %d, want 8", rep.DirectInMemory)
	}
}

// TestScanDetectsInMemorySubstitutes proves the identity stand-ins are detected.
func TestScanDetectsInMemorySubstitutes(t *testing.T) {
	root := writeTree(t, map[string]string{
		"router/cmsadmin/admin.go": `package cmsadmin

import "github.com/x/identity"

func build() { _ = identity.NewMapIndex(); _ = identity.NewMapCache() }
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "router/cmsadmin/admin.go")
	if len(fs) != 2 {
		t.Fatalf("findings = %d, want 2 (NewMapIndex + NewMapCache)", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want memorystore/uncovered", f)
		}
	}
	if rep.DirectInMemory != 2 {
		t.Fatalf("DirectInMemory = %d, want 2", rep.DirectInMemory)
	}
}

// TestScanDetectsCompositeMemoryStore proves MemoryStore{} literal detection.
func TestScanDetectsCompositeMemoryStore(t *testing.T) {
	root := writeTree(t, map[string]string{
		"router/mount.go": `package router

import "github.com/x/service/demo"

func mount() { _ = &demo.MemoryStore{} }
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "router/mount.go")
	if len(fs) != 1 || fs[0].Kind != KindMemoryStore || fs[0].Disposition != DispositionUncovered {
		t.Fatalf("findings = %+v, want one memorystore/uncovered", fs)
	}
}

// TestScanDetectsFunctionValueAlias locks the function-value-alias form: a bare
// constructor reference used as a value (var newStore = seckill.NewMemoryStore)
// is a hard masquerade and must be Uncovered — never silently missed.
func TestScanDetectsFunctionValueAlias(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/seckill"

var newStore = seckill.NewMemoryStore
var newIndex = NewMapIndex
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 2 {
		t.Fatalf("findings = %d, want 2 (qualified + unqualified function value)", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindMemoryStore || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want memorystore/uncovered", f)
		}
	}
	if rep.DirectInMemory != 2 {
		t.Fatalf("DirectInMemory = %d, want 2", rep.DirectInMemory)
	}
}

// TestScanDetectsTypeAssertion locks the type-assertion form: x.(MemoryStore)
// in production wiring is Uncovered.
func TestScanDetectsTypeAssertion(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/seckill"

func f(x any) { _ = x.(seckill.MemoryStore) }
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 1 {
		t.Fatalf("findings = %d, want 1", len(fs))
	}
	if fs[0].Kind != KindMemoryStore || fs[0].Disposition != DispositionUncovered || fs[0].Marker != "MemoryStore" {
		t.Fatalf("finding = %+v, want memorystore/uncovered/MemoryStore", fs[0])
	}
}

// TestScanDetectsTypeSwitchCase locks the type-switch-case form:
// case seckill.MemoryStore: in production wiring is Uncovered.
func TestScanDetectsTypeSwitchCase(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/seckill"

func f(x any) {
	switch x.(type) {
	case seckill.MemoryStore:
		_ = x
	}
}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 1 {
		t.Fatalf("findings = %d, want 1", len(fs))
	}
	if fs[0].Kind != KindMemoryStore || fs[0].Disposition != DispositionUncovered || fs[0].Marker != "MemoryStore" {
		t.Fatalf("finding = %+v, want memorystore/uncovered/MemoryStore", fs[0])
	}
}

// TestScanDetectsMethodExpression locks the method-expression form:
// (*seckill.MemoryStore).Find in production wiring is Uncovered.
func TestScanDetectsMethodExpression(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

import "github.com/x/service/seckill"

var find = (*seckill.MemoryStore).Find
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 1 {
		t.Fatalf("findings = %d, want 1", len(fs))
	}
	if fs[0].Kind != KindMemoryStore || fs[0].Disposition != DispositionUncovered || fs[0].Marker != "MemoryStore" {
		t.Fatalf("finding = %+v, want memorystore/uncovered/MemoryStore", fs[0])
	}
}

// TestScanClassifiesPlaceholder proves the three comment dispositions. mountC
// has two deferral clauses separated by a ";" (now a clause separator), so it
// yields two uncovered placeholders; mountD is not a finding.
func TestScanClassifiesPlaceholder(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// mountA: the real GORM store replaces MemoryStore for production.
func mountA() {}

// mountB: 缺前置不把
// MemoryStore 占位冒充生产。
func mountB() {}

// mountC: the service ships only MemoryStore; the integrator wires the real tables.
func mountC() {}

// mountD: the GormStore and MemoryStore both satisfy the interface.
func mountD() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")

	var replaced, failClosed, uncovered []Finding
	for _, f := range fs {
		switch f.Disposition {
		case DispositionReplaced:
			replaced = append(replaced, f)
		case DispositionFailClosed:
			failClosed = append(failClosed, f)
		case DispositionUncovered:
			uncovered = append(uncovered, f)
		}
	}

	if len(replaced) != 1 || replaced[0].Line != 3 || replaced[0].Kind != KindReplaced {
		t.Fatalf("replaced = %+v, want one at line 3", replaced)
	}
	if len(failClosed) != 1 || failClosed[0].Line != 7 || failClosed[0].Kind != KindPlaceholder {
		t.Fatalf("failClosed = %+v, want one placeholder at line 7", failClosed)
	}
	if len(uncovered) != 2 || uncovered[0].Line != 10 || uncovered[0].Kind != KindPlaceholder {
		t.Fatalf("uncovered = %+v, want two placeholders at line 10", uncovered)
	}
	if len(fs) != 4 {
		t.Fatalf("total findings = %d, want 4 (mountD is not a finding)", len(fs))
	}
}

// TestSentenceScopedFailClosedSingleLine: an unrelated fail-closed phrase in a
// different sentence of the same line must not mask a placeholder.
func TestSentenceScopedFailClosedSingleLine(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The gate is fail-closed when missing. The coupon service ships only MemoryStore; the integrator wires the real tables.
func mount() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	for _, f := range fs {
		if f.Disposition == DispositionFailClosed {
			t.Fatalf("unrelated fail-closed must not mask placeholder: %+v", f)
		}
	}
	if len(fs) == 0 {
		t.Fatalf("no placeholder finding, want the uncovered placeholder")
	}
}

// TestSentenceScopedFailClosedBlockComment: two sentences on two block-comment
// lines are independent.
func TestSentenceScopedFailClosedBlockComment(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

func mount() {
	/* The gate is fail-closed when missing.
	   The coupon service ships only MemoryStore; the integrator wires the real tables. */
}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	for _, f := range fs {
		if f.Disposition == DispositionFailClosed {
			t.Fatalf("unrelated fail-closed must not mask placeholder: %+v", f)
		}
	}
	if len(fs) == 0 {
		t.Fatalf("no placeholder finding, want the uncovered placeholder")
	}
}

// TestClauseScopedFailClosed locks the fail-closed clause scoping: a fail-closed
// phrase separated from a placeholder by a semicolon, a comma+但, or a // line
// boundary beginning a conjunction must NOT mask the placeholder.
func TestClauseScopedFailClosed(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The integrator wires the real tables; the gate is fail-closed when missing.
func a() {}

// The integrator wires the real tables
// and the gate is fail-closed when missing.
func b() {}

// 缺前置不挂载，但 coupon ships only MemoryStore 且 integrator wires later。
func c() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	for _, f := range fs {
		if f.Disposition == DispositionFailClosed {
			t.Fatalf("cross-clause fail-closed must not mask placeholder: %+v", f)
		}
	}
	if len(fs) == 0 {
		t.Fatalf("no placeholder finding, want the uncovered placeholders")
	}
}

// TestSlashSeparatesFailClosedFromDeferral locks the space-delimited " / "
// clause separator: a fail-closed phrase before " / " must not mask an
// "integrator wires later" placeholder after it, while an unspaced
// "GORM/Valkey" stays one clause and one phrase.
func TestSlashSeparatesFailClosedFromDeferral(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// 缺前置不挂载 / integrator wires the real tables later.
func a() {}

// fail-closed when missing / the coupon service ships only MemoryStore.
func b() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	for _, f := range fs {
		if f.Disposition == DispositionFailClosed {
			t.Fatalf("slash-separated fail-closed must not mask placeholder: %+v", f)
		}
	}
	var uncovered int
	for _, f := range fs {
		if f.Disposition == DispositionUncovered {
			uncovered++
		}
	}
	if uncovered != 2 {
		t.Fatalf("uncovered = %d, want 2 (one per slash-separated clause)", uncovered)
	}
}

// TestCrossLineFailClosedDoesNotMaskDeferral locks the cross-line fail-closed
// fix: a complete fail-closed statement on one // line must not mask an
// "integrator wires later" placeholder on the following line, even when there
// is no sentence-ending punctuation between them. The reason-only "缺前置"
// continues the clause, so the same-line-spanning "缺前置不把 / MemoryStore
// 占位冒充生产。" stays fail-closed (see TestScanClassifiesPlaceholder mountB).
func TestCrossLineFailClosedDoesNotMaskDeferral(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// 缺前置不挂载
// integrator wires the real tables later.
func a() {}

// fail-closed when missing
// The integrator wires the real tables later.
func b() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	var uncovered []Finding
	for _, f := range fs {
		if f.Disposition == DispositionFailClosed {
			t.Fatalf("cross-line fail-closed must not mask placeholder: %+v", f)
		}
		if f.Disposition == DispositionUncovered {
			uncovered = append(uncovered, f)
		}
	}
	if len(uncovered) != 2 {
		t.Fatalf("uncovered = %d, want 2 (one per line pair)", len(uncovered))
	}
	for _, f := range uncovered {
		if !strings.Contains(strings.ToLower(f.Marker), "integrator wires") {
			t.Fatalf("uncovered finding = %+v, want integrator-wires placeholder", f)
		}
	}
}

// TestFutureReplaceNotReplaced locks the future/obligation form: future/negated
// "will/must replace MemoryStore" is a deferral, never a "replaced" assertion.
func TestFutureReplaceNotReplaced(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The real store will replace MemoryStore once the integrator wires the tables.
func a() {}

// The integrator must replace MemoryStore with the real GORM store later.
func b() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	if len(fs) == 0 {
		t.Fatalf("no finding, want the uncovered deferral placeholders")
	}
	for _, f := range fs {
		if f.Disposition == DispositionReplaced {
			t.Fatalf("future replace misjudged as replaced: %+v", f)
		}
		if f.Disposition != DispositionUncovered || f.Kind != KindPlaceholder {
			t.Fatalf("finding = %+v, want placeholder/uncovered", f)
		}
	}
}

// TestNegatedReplacedNotReplaced: a negated "does not replace MemoryStore" is a
// deferral, never a replaced assertion.
func TestNegatedReplacedNotReplaced(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The real store does not replace MemoryStore; the integrator wires the real tables.
func mount() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	if len(fs) == 0 {
		t.Fatalf("no finding, want the deferral placeholder")
	}
	for _, f := range fs {
		if f.Disposition == DispositionReplaced {
			t.Fatalf("negated replace misjudged as replaced: %+v", f)
		}
	}
}

// TestNegatedInflectedReplacedIsUncovered locks the negated inflected form:
// "never replaces MemoryStore" / "has not replaced MemoryStore yet" is a
// deferral surfaced as Uncovered — never silently dropped (previously it fell
// through with no finding) and never misjudged as Replaced.
func TestNegatedInflectedReplacedIsUncovered(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The real store never replaces MemoryStore here.
func a() {}

// The real store has not replaced MemoryStore yet.
func b() {}

// MemoryStore is never replaced by a GORM store.
func c() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	if len(fs) != 3 {
		t.Fatalf("findings = %d, want 3 (one negated replace per function)", len(fs))
	}
	for _, f := range fs {
		if f.Kind != KindPlaceholder || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want placeholder/uncovered", f)
		}
	}
	if len(rep.Unreplaced) != 3 {
		t.Fatalf("unreplaced = %d, want 3", len(rep.Unreplaced))
	}
}

// TestIntegratorImplementsPlaceholder locks the "integrator implements …
// in-memory store" deferral (the real collect/runs.go:109-110 form): an
// interface the integrator implements against the real table, with tests on an
// in-memory store, is an honest placeholder surfaced as Uncovered.
func TestIntegratorImplementsPlaceholder(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/collect/runs/runs.go": `package runs

// Store is the read boundary. The integrator implements it against the
// collect_run table; tests use an in-memory store. A missing run is reported as
// not found.
type Store interface {
	List() error
}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/collect/runs/runs.go")
	if len(fs) == 0 {
		t.Fatalf("no finding, want the integrator-implements + in-memory-store deferrals")
	}
	for _, f := range fs {
		if f.Kind != KindPlaceholder || f.Disposition != DispositionUncovered {
			t.Fatalf("finding = %+v, want placeholder/uncovered", f)
		}
	}
	if len(fs) != 2 {
		t.Fatalf("findings = %d, want 2 (integrator implements + in-memory store)", len(fs))
	}
}

// TestReplacedDoesNotMaskDeferral locks the deferral-beats-replaced fix: a
// clause that both asserts "replaces MemoryStore" and defers "integrator wires
// later"/"ships only MemoryStore" is Uncovered, never Replaced. A contradictory
// half-replacement is a deferral, not a completed wiring.
func TestReplacedDoesNotMaskDeferral(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The real store replaces MemoryStore and the integrator wires the real tables later.
func a() {}

// it replaces MemoryStore and ships only MemoryStore
func b() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	if len(fs) == 0 {
		t.Fatalf("no finding, want the uncovered deferral placeholders")
	}
	for _, f := range fs {
		if f.Disposition == DispositionReplaced {
			t.Fatalf("deferral in same clause must beat replaced: %+v", f)
		}
		if f.Disposition != DispositionUncovered || f.Kind != KindPlaceholder {
			t.Fatalf("finding = %+v, want placeholder/uncovered", f)
		}
	}
}

// TestCaseInsensitivePhrases locks the case-insensitivity fix: capitalized
// "Integrator wires" is still matched.
func TestCaseInsensitivePhrases(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// The Integrator wires the real tables later.
func mount() {}
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	if len(fs) == 0 {
		t.Fatalf("no finding, want the capitalized deferral placeholder")
	}
	if fs[0].Disposition != DispositionUncovered || fs[0].Kind != KindPlaceholder {
		t.Fatalf("finding = %+v, want placeholder/uncovered", fs[0])
	}
}

// TestScanSkipsTestFiles proves _test.go files are never scanned.
func TestScanSkipsTestFiles(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler_test.go": `package demo
import "github.com/x/service/demo"
var s = demo.NewMemoryStore()
`,
	})

	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %d, want 0 (test files skipped)", len(rep.Findings))
	}
}

// TestScanMissingDirFails locks the fail-safe: a missing wiring directory is an
// error, never a silent partial scan.
func TestScanMissingDirFails(t *testing.T) {
	root := t.TempDir() // no wiring dirs created
	if _, err := Scan(root); err == nil {
		t.Fatal("Scan on a root with no wiring dirs returned nil error, want missing-dir error")
	}
}

// TestClassificationOrder proves the precedence: a deferral placeholder beats a
// replaced assertion (contradictory half-replacement is uncovered), a
// fail-closed phrase in the same clause beats the deferral, a future/negated
// replace is a deferral, and a negated inflected replace is uncovered (not
// dropped).
func TestClassificationOrder(t *testing.T) {
	f, ok := classifyClause("x.go", mkClause("it replaces MemoryStore and ships only MemoryStore"))
	if !ok || f.Disposition != DispositionUncovered || f.Kind != KindPlaceholder {
		t.Fatalf("deferral-beats-replaced: %+v ok=%v, want placeholder/uncovered", f, ok)
	}

	f, ok = classifyClause("x.go", mkClause("it replaces MemoryStore for production"))
	if !ok || f.Disposition != DispositionReplaced {
		t.Fatalf("replaced precedence: %+v ok=%v", f, ok)
	}

	f, ok = classifyClause("x.go", mkClause("缺前置 fail-closed 不挂载 MemoryStore 占位"))
	if !ok || f.Disposition != DispositionFailClosed {
		t.Fatalf("fail-closed precedence: %+v ok=%v", f, ok)
	}

	f, ok = classifyClause("x.go", mkClause("will replace MemoryStore later"))
	if !ok || f.Disposition != DispositionUncovered || f.Kind != KindPlaceholder {
		t.Fatalf("future replace = %+v ok=%v, want placeholder/uncovered", f, ok)
	}

	f, ok = classifyClause("x.go", mkClause("the real store never replaces MemoryStore"))
	if !ok || f.Disposition != DispositionUncovered || f.Kind != KindPlaceholder {
		t.Fatalf("negated inflected replace = %+v ok=%v, want placeholder/uncovered", f, ok)
	}
}

// TestQ99 is the Q99 domain entry for the production-wiring scan gate. It runs
// the real baseline: scans server/initialize, server/router and server/api/v1,
// asserts the known evidence points are classified exactly, asserts the
// in-memory substitutes wired into production routers are surfaced and every
// in-memory code reference is Uncovered and listed, and proves every uncovered
// point carries a reason. Component-level check, not whole-site.
func TestQ99(t *testing.T) {
	rep, err := Scan(ServerRoot())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	t.Run("NoCanonicalMemoryStoreReference", func(t *testing.T) {
		for _, f := range rep.Findings {
			if f.Kind == KindMemoryStore && isCanonicalMemoryStoreMarker(f.Marker) {
				t.Fatalf("canonical MemoryStore referenced in production wiring: %s:%d (marker %q)", f.File, f.Line, f.Marker)
			}
		}
	})

	t.Run("KnownInMemorySubstitutesUncovered", func(t *testing.T) {
		files := []string{
			"router/cmsadmin/admin.go",
			"router/cmsadmin/config.go",
			"router/schedules/schedules.go",
			"initialize/router_biz.go",
		}
		for _, f := range files {
			n := 0
			for _, fd := range rep.Findings {
				if fd.File == f && fd.Kind == KindMemoryStore {
					n++
					if fd.Disposition != DispositionUncovered {
						t.Fatalf("%s in-memory substitute disposition = %q, want uncovered", f, fd.Disposition)
					}
				}
			}
			if n < 2 {
				t.Fatalf("%s: in-memory substitute findings = %d, want >= 2", f, n)
			}
		}
		if rep.DirectInMemory < 8 {
			t.Fatalf("DirectInMemory = %d, want >= 8", rep.DirectInMemory)
		}
	})

	t.Run("KnownPlaceholdersAreUncovered", func(t *testing.T) {
		cases := []struct {
			file, marker string
			line         int
		}{
			{"api/v1/points/coupon/handler.go", "ships only MemoryStore", 38},
			{"api/v1/points/seckill/handler.go", "GORM adapter", 41},
			{"api/v1/points/task/task.go", "GORM adapter", 51},
			{"api/v1/collect/runs/runs.go", "integrator implements", 109},
		}
		for _, c := range cases {
			found := false
			for _, f := range rep.Findings {
				if f.File == c.file && f.Line == c.line &&
					f.Kind == KindPlaceholder && f.Disposition == DispositionUncovered &&
					strings.Contains(strings.ToLower(f.Marker), strings.ToLower(c.marker)) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%s:%d missing placeholder/uncovered finding containing %q", c.file, c.line, c.marker)
			}
		}
	})

	t.Run("KnownFailClosedIsNotUncovered", func(t *testing.T) {
		f, ok := findingAt(rep, "initialize/router_biz.go", 22)
		if !ok {
			t.Fatalf("initialize/router_biz.go:22 missing from findings")
		}
		if f.Disposition != DispositionFailClosed {
			t.Fatalf("router_biz.go:22 disposition = %q, want fail_closed (reason=%q)", f.Disposition, f.Reason)
		}
		for _, u := range rep.Unreplaced {
			if u.File == "initialize/router_biz.go" && u.Line == 22 {
				t.Fatalf("router_biz.go:22 wrongly in unreplaced list")
			}
		}
	})

	t.Run("KnownReplaced", func(t *testing.T) {
		f, ok := findingAt(rep, "api/v1/cmsadmin/options/config_store.go", 6)
		if !ok {
			t.Fatalf("api/v1/cmsadmin/options/config_store.go:6 missing from findings")
		}
		if f.Disposition != DispositionReplaced {
			t.Fatalf("config_store.go:6 disposition = %q, want replaced (reason=%q)", f.Disposition, f.Reason)
		}
	})

	t.Run("EveryMemoryStoreUncovered", func(t *testing.T) {
		if rep.DirectInMemory == 0 {
			t.Fatal("DirectInMemory = 0; the in-memory substitutes wired into production routers must be detected")
		}
		for _, f := range rep.Findings {
			if f.Kind != KindMemoryStore {
				continue
			}
			if f.Disposition != DispositionUncovered {
				t.Fatalf("memorystore finding %s:%d disposition = %q, want uncovered", f.File, f.Line, f.Disposition)
			}
			inList := false
			for _, u := range rep.Unreplaced {
				if u == f {
					inList = true
					break
				}
			}
			if !inList {
				t.Fatalf("memorystore finding %s:%d (%q) not in unreplaced list", f.File, f.Line, f.Marker)
			}
		}
	})

	t.Run("UnreplacedAllHaveReasonsAndReadable", func(t *testing.T) {
		for _, u := range rep.Unreplaced {
			if u.Reason == "" {
				t.Fatalf("unreplaced %s:%d missing reason", u.File, u.Line)
			}
			if u.Marker == "" {
				t.Fatalf("unreplaced %s:%d missing marker", u.File, u.Line)
			}
		}
		if len(rep.Unreplaced) == 0 {
			t.Fatal("unreplaced list empty; the known store-adapter deferrals must be surfaced")
		}
		if len(rep.Unreplaced) < 60 {
			t.Fatalf("unreplaced count = %d, want >= 60 (under-reporting guard)", len(rep.Unreplaced))
		}
		list := rep.UnreplacedList()
		if !strings.Contains(list, "unreplaced production wiring points:") {
			t.Fatalf("UnreplacedList() lacks header: %q", list)
		}
		t.Logf("unreplaced count = %d", len(rep.Unreplaced))
	})
}

// isCanonicalMemoryStoreMarker reports whether the marker is the canonical test
// store (NewMemoryStore / new(MemoryStore) / make(MemoryStore) / MemoryStore{} /
// MemoryStore type), as opposed to the identity stand-ins NewMapIndex/NewMapCache.
func isCanonicalMemoryStoreMarker(m string) bool {
	switch m {
	case "NewMemoryStore", "new(MemoryStore)", "make(MemoryStore)", "MemoryStore{}", "MemoryStore":
		return true
	}
	return false
}

func findingAt(rep Report, file string, line int) (Finding, bool) {
	for _, f := range rep.Findings {
		if f.File == file && f.Line == line {
			return f, true
		}
	}
	return Finding{}, false
}

// TestScanDetectsBareConstructorIdentifier proves a bare function-value
// reference (s := NewMemoryStore; _ = s) is surfaced — it names the in-memory
// constructor even without a call site.
func TestScanDetectsBareConstructorIdentifier(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

func handler() {
	s := NewMemoryStore
	_ = s
}
`,
	})
	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 1 || fs[0].Marker != "NewMemoryStore" || fs[0].Disposition != DispositionUncovered {
		t.Fatalf("findings = %+v, want one NewMemoryStore/uncovered", fs)
	}
}

// TestScanDetectsDirectTypeConversion proves the direct conversion form
// return MemoryStore(x) is surfaced, not silently dropped.
func TestScanDetectsDirectTypeConversion(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/v1/demo/handler.go": `package demo

func handler() any {
	var x any
	return MemoryStore(x)
}
`,
	})
	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "api/v1/demo/handler.go")
	if len(fs) != 1 || fs[0].Marker != "MemoryStore" || fs[0].Disposition != DispositionUncovered {
		t.Fatalf("findings = %+v, want one MemoryStore/uncovered", fs)
	}
}

// TestScanClassifiesContractedAndFutureNegation proves contracted ("isn't",
// "hasn't") and future ("will be") negation forms are surfaced Uncovered, never
// silently dropped or misclassified as replaced.
func TestScanClassifiesContractedAndFutureNegation(t *testing.T) {
	root := writeTree(t, map[string]string{
		"initialize/wiring.go": `package initialize

// mountA: the real store hasn't replaced MemoryStore yet.
func mountA() {}

// mountB: MemoryStore isn't replaced by a GORM store.
func mountB() {}

// mountC: MemoryStore will be replaced by a GORM store later.
func mountC() {}
`,
	})
	rep, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	fs := findByFile(rep, "initialize/wiring.go")
	uncovered := 0
	for _, f := range fs {
		if f.Disposition == DispositionUncovered {
			uncovered++
		} else {
			t.Fatalf("finding at line %d has disposition %v, want uncovered", f.Line, f.Disposition)
		}
	}
	if uncovered != 3 {
		t.Fatalf("uncovered = %d, want 3 (all three negated/future forms)", uncovered)
	}
}
