package prodwiring

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"
)

// Disposition is the three-state classification of a detected wiring point.
type Disposition string

const (
	// DispositionReplaced means the real Store is already wired (the comment
	// records that it replaces MemoryStore). Not in the unreplaced list.
	DispositionReplaced Disposition = "replaced"
	// DispositionFailClosed means the dependency is missing and the code fails
	// closed (does not mount) rather than masquerading. Not in the unreplaced
	// list.
	DispositionFailClosed Disposition = "fail_closed"
	// DispositionUncovered means the point is honestly recorded as 未覆盖 with a
	// reason: the real adapter is not yet wired. Reported in the unreplaced list.
	DispositionUncovered Disposition = "uncovered"
)

// Kind is the signal kind of a finding.
type Kind string

const (
	// KindMemoryStore is an in-memory test substitute referenced in code
	// (NewMemoryStore() / MemoryStore{} / new(MemoryStore) / a MemoryStore type
	// annotation in any form — pointer, slice, map, chan, generic index, type
	// alias / defined type / struct field / make(...) / (*MemoryStore)(nil) /
	// a function-value alias (var newStore = NewMemoryStore) / a type assertion
	// (x.(MemoryStore)) / a type-switch case / a method expression
	// ((*MemoryStore).Find) / NewMapIndex / NewMapCache ...): a hard masquerade,
	// always Uncovered.
	KindMemoryStore Kind = "memorystore"
	// KindPlaceholder is a comment deferring the real store adapter
	// ("ships only MemoryStore" / "GORM adapter" / "integrator wires" /
	// "integrator implements" / "in-memory store" / "待联调").
	KindPlaceholder Kind = "placeholder"
	// KindReplaced is a comment recording that the real adapter replaces
	// MemoryStore.
	KindReplaced Kind = "replaced"
)

// Finding is one detected wiring point.
type Finding struct {
	File        string      // path relative to the scanned root, slash-separated
	Line        int         // 1-based line number
	Kind        Kind        // signal kind
	Marker      string      // the matched phrase (evidence)
	Disposition Disposition // classification
	Reason      string      // why (esp. for Uncovered)
}

// Report is the result of a scan.
type Report struct {
	// Findings is every detected point, sorted by file then line.
	Findings []Finding
	// Unreplaced is the subset of Findings with DispositionUncovered — the
	// 「未替换清单」.
	Unreplaced []Finding
	// DirectInMemory counts KindMemoryStore findings (in-memory test substitutes
	// wired straight into a production path).
	DirectInMemory int
}

// UnreplacedList renders the unreplaced list as a deterministic, human-readable
// multi-line text (one finding per line, already sorted by file then line),
// suitable for logging or a CI summary. Each line carries the marker so the
// evidence is distinguishable.
func (r Report) UnreplacedList() string {
	var b strings.Builder
	fmt.Fprintf(&b, "unreplaced production wiring points: %d\n", len(r.Unreplaced))
	for _, f := range r.Unreplaced {
		fmt.Fprintf(&b, "  %s:%d (%s) %q %s\n", f.File, f.Line, f.Kind, f.Marker, f.Reason)
	}
	return b.String()
}

// ServerRoot returns the absolute path of the server module root, derived from
// this file's own location so it also works when the module is copied into a
// container workdir. This file sits at
// <root>/server/integration/q99/prodwiring/scan.go, so the module root is three
// levels up (prodwiring → q99 → integration → server).
func ServerRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

// wiringDirs are the production wiring directories scanned, relative to the
// server module root.
var wiringDirs = []string{"initialize", "router", filepath.Join("api", "v1")}

// deferralPhrases mark a placeholder / not-yet-wired store or dependency
// adapter: the real GORM/Valkey/driver adapter is not yet landed and the
// integrator wires it later. Bare "MemoryStore" is deliberately NOT a trigger —
// only the masquerade forms ("ships only MemoryStore", "MemoryStore 占位",
// "MemoryStore for tests", the future/obligation "replace MemoryStore") are, so
// a comment that merely names MemoryStore next to a real GormStore is not a
// false positive. "replace MemoryStore" (the bare, uninflected form) is a
// DEFERRAL, not a replaced assertion: the positive "already replaced" form is
// always "replaces/replaced MemoryStore" (see replacedPhrases).
var deferralPhrases = []string{
	"ships only MemoryStore",
	"no GORM",
	"GORM adapter",
	"GORM/Valkey",
	"not yet landed",
	"not yet wired",
	"not wired yet",
	"MemoryStore 占位",
	"占位冒充",
	"MemoryStore for tests",
	"integrator wires",
	"integrator implements",
	"in-memory store",
	"in-memory stand-in",
	"待联调",
	"replace MemoryStore",
}

// failClosedPhrases mark an explicit safe deferral: the dependency is missing
// and the code fails closed (does not mount), so the placeholder is never
// exposed to a real request.
var failClosedPhrases = []string{
	"fail-closed",
	"fail closed",
	"不挂载",
	"缺前置",
	"缺依赖安全失败",
}

// failClosedActionPhrases are the fail-closed phrases that form a complete,
// self-contained statement ("not mounted" / "fail-closed" / "safe failure").
// When a comment line carries one of these, the clause is closed at the line
// boundary even without sentence-ending punctuation, so a fail-closed phrase on
// that line can never mask a placeholder on the following line. The reason-only
// phrase "缺前置" is deliberately NOT here: it is a reason that requires a
// following verb, so "缺前置不把\nMemoryStore 占位冒充生产。" remains one clause
// (fail-closed), while "缺前置不挂载\nintegrator wires later" is two clauses
// (the placeholder stays uncovered).
var failClosedActionPhrases = []string{
	"fail-closed",
	"fail closed",
	"不挂载",
	"缺依赖安全失败",
}

// replacedPhrases mark a comment that records the real adapter already
// replacing the MemoryStore placeholder. Only the inflected present/past forms
// ("replaces/replaced MemoryStore") are positive; the bare "replace MemoryStore"
// is a deferral (future/obligation/negation), never a replaced assertion.
var replacedPhrases = []string{
	"replaces MemoryStore",
	"replaced MemoryStore",
}

// replaceNegations are the negation words that turn a "replaces/replaced
// MemoryStore" assertion into a deferral (e.g. "never replaces MemoryStore").
var replaceNegations = []string{
	"does not", "do not", "did not", "doesn't", "don't", "didn't",
	"is not", "isn't", "are not", "aren't", "was not", "wasn't",
	"were not", "weren't", "has not", "hasn't", "have not", "haven't",
	"had not", "hadn't", "will not", "will be", "never", "won't", "cannot", "can't", "not yet", "not ",
	"尚未", "未替换", "不替换", "没有替换",
}

// clauseConjunctions start a new clause at a // line boundary, so a fail-closed
// phrase on a later clause can never mask a placeholder on an earlier clause.
// They are matched as a prefix of the (comment-marker-stripped, lowercased)
// line text.
var clauseConjunctions = []string{
	"and ", "but ", "or ", "nor ", "while ", "yet ", "so ", "then ",
	"但", "但是", "而", "且", "同时", "然而", "不过", "另外", "此外", "则",
}

// inMemoryConstructors are the constructor names of the in-memory test
// stand-ins that must never be wired into a production path. NewMemoryStore is
// the canonical test store; NewMapIndex / NewMapCache are the identity
// reverse-index / revocation-cache stand-ins (production uses RedisIndex /
// BlackCache, see service/cmsadmin/identity/token_index.go).
var inMemoryConstructors = map[string]bool{
	"NewMemoryStore": true,
	"NewMapIndex":    true,
	"NewMapCache":    true,
}

// inMemoryTypes are the type names of the same stand-ins, used for
// composite-literal (MemoryStore{}), builtin-new (new(MemoryStore)),
// builtin-make (make([]MemoryStore, 0)), and direct type-reference
// (var s MemoryStore / *MemoryStore / []MemoryStore / map[string]MemoryStore /
// chan MemoryStore / demo.List[MemoryStore] / type alias or defined type /
// (*MemoryStore)(nil) / type assertion / type-switch case / method expression)
// forms.
var inMemoryTypes = map[string]bool{
	"MemoryStore": true,
	"MapIndex":    true,
	"MapCache":    true,
}

// Scan walks the three production wiring directories under root and returns the
// classified findings plus the unreplaced list. A missing wiring directory is an
// error (never a silent partial scan).
func Scan(root string) (Report, error) {
	var rep Report
	for _, dir := range wiringDirs {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); err != nil {
			return Report{}, fmt.Errorf("prodwiring: wiring dir missing: %s: %w", dir, err)
		}
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			findings, err := scanFile(root, path)
			if err != nil {
				return err
			}
			rep.Findings = append(rep.Findings, findings...)
			return nil
		})
		if err != nil {
			return Report{}, err
		}
	}

	sort.Slice(rep.Findings, func(i, j int) bool {
		if rep.Findings[i].File != rep.Findings[j].File {
			return rep.Findings[i].File < rep.Findings[j].File
		}
		return rep.Findings[i].Line < rep.Findings[j].Line
	})

	for _, f := range rep.Findings {
		if f.Kind == KindMemoryStore {
			rep.DirectInMemory++
		}
		if f.Disposition == DispositionUncovered {
			rep.Unreplaced = append(rep.Unreplaced, f)
		}
	}
	return rep, nil
}

// scanFile parses one non-test .go file and returns its findings.
func scanFile(root, path string) ([]Finding, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)

	var out []Finding

	// In-memory test substitute references (hard masquerade): every AST form in
	// which an in-memory stand-in can leak into a production path. Dedup by
	// (line, marker) so a constructor call and its inner SelectorExpr / Ident
	// node never produce two findings for one reference.
	seen := map[string]bool{}
	report := func(line int, marker string) {
		if line <= 0 || marker == "" {
			return
		}
		key := fmt.Sprintf("%d:%s", line, marker)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, memoryStoreFinding(rel, line, marker))
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if name := inMemoryCallName(x); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			} else if name := inMemoryNewCall(x); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			} else if name := inMemoryTypeConversion(x); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			}
		case *ast.CompositeLit:
			if name := inMemoryTypeName(x.Type); name != "" {
				report(fset.Position(x.Pos()).Line, name+"{}")
			}
		case *ast.Ident:
			// A bare function-value reference (var s = NewMemoryStore; _ = s)
			// still names the in-memory constructor, so it must be surfaced even
			// without a call site.
			if inMemoryConstructors[x.Name] {
				report(fset.Position(x.Pos()).Line, x.Name)
			}
		case *ast.SelectorExpr:
			// A function-value alias (var newStore = seckill.NewMemoryStore) or
			// a method expression on an in-memory type (var f = (*seckill.MemoryStore).Find).
			if inMemoryConstructors[x.Sel.Name] {
				report(fset.Position(x.Pos()).Line, x.Sel.Name)
			} else if name := inMemoryTypeExpr(x.X); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			}
		case *ast.TypeAssertExpr:
			if name := inMemoryTypeExpr(x.Type); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			}
		case *ast.TypeSwitchStmt:
			for _, stmt := range x.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, te := range cc.List {
					if name := inMemoryTypeExpr(te); name != "" {
						report(fset.Position(te.Pos()).Line, name)
					}
				}
			}
		case *ast.ValueSpec:
			if x.Type != nil {
				if name := inMemoryTypeExpr(x.Type); name != "" {
					report(fset.Position(x.Pos()).Line, name)
				}
			}
			for _, v := range x.Values {
				if id, ok := v.(*ast.Ident); ok && inMemoryConstructors[id.Name] {
					report(fset.Position(id.Pos()).Line, id.Name)
				}
			}
		case *ast.Field:
			if name := inMemoryTypeExpr(x.Type); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			}
		case *ast.TypeSpec:
			if name := inMemoryTypeExpr(x.Type); name != "" {
				report(fset.Position(x.Pos()).Line, name)
			}
		}
		return true
	})

	// Comment classification, clause-scoped: the comment text is split into
	// clauses (on sentence-ending and clause-ending punctuation, on a // line
	// boundary that begins a conjunction, on a // line boundary that ends a
	// complete fail-closed statement, and on a space-delimited " / "), then each
	// clause is classified independently. This guarantees the fail-closed
	// override and the "replaced" assertion can only apply to the SAME clause as
	// the placeholder.
	for _, cg := range f.Comments {
		for _, s := range commentClauses(cg, fset) {
			finding, ok := classifyClause(rel, s)
			if ok {
				out = append(out, finding)
			}
		}
	}

	return out, nil
}

func memoryStoreFinding(file string, line int, marker string) Finding {
	return Finding{
		File: file, Line: line, Kind: KindMemoryStore, Marker: marker,
		Disposition: DispositionUncovered,
		Reason:      "in-memory test substitute referenced in production wiring (masquerade, never fail-closed)",
	}
}

// clause is one comment clause. text is the clause with newlines joined by
// spaces; runeLine[i] is the 1-based source line of the i-th rune of text.
type clause struct {
	text     string
	runeLine []int
}

// lineOf returns the source line of the first (case-insensitive) occurrence of
// phrase in the clause, or 0 when absent.
func (c clause) lineOf(phrase string) int {
	idx := strings.Index(strings.ToLower(c.text), strings.ToLower(phrase))
	if idx < 0 || len(c.runeLine) == 0 {
		return 0
	}
	r := utf8.RuneCountInString(c.text[:idx])
	if r >= len(c.runeLine) {
		r = len(c.runeLine) - 1
	}
	return c.runeLine[r]
}

// isClauseSeparator reports whether r ends a clause. Sentence-ending (. ! ?
// 。 ！ ？) and clause-ending (; ； , ，) punctuation all split, so a fail-closed
// phrase in a different clause can never mask a placeholder.
func isClauseSeparator(r rune) bool {
	switch r {
	case '.', '!', '?', '。', '！', '？', ';', '；', ',', '，':
		return true
	}
	return false
}

// isLineComment reports whether text is a //-style comment (single line).
func isLineComment(text string) bool { return strings.HasPrefix(text, "//") }

// startsClause reports whether a // comment line begins a new clause (its
// first word, after stripping the // marker, is a conjunction). It is the
// clause-boundary heuristic at // line boundaries.
func startsClause(text string) bool {
	t := strings.TrimSpace(strings.TrimPrefix(text, "//"))
	lower := strings.ToLower(t)
	for _, cj := range clauseConjunctions {
		if strings.HasPrefix(lower, cj) {
			return true
		}
	}
	return false
}

// endsFailClosedAction reports whether the accumulated clause text carries a
// complete fail-closed action phrase ("不挂载"/"fail-closed"/"fail closed"/
// "缺依赖安全失败"). A comment line that carries one is a self-contained
// statement, so the clause ends at that line boundary even without punctuation;
// a fail-closed phrase on such a line must not mask a placeholder on the next
// line. The reason-only "缺前置" is not an action phrase and keeps the clause
// open across the line boundary.
func endsFailClosedAction(text string) bool {
	lower := strings.ToLower(text)
	for _, p := range failClosedActionPhrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// commentClauses splits a comment group's text into clauses, each with a
// per-rune line map. It processes the raw ast.Comment.Text rune-by-rune and
// tracks line numbers across newlines. Clause-ending punctuation ends a clause;
// a " / " (slash surrounded by spaces) ends a clause; a // line that begins a
// conjunction ends the current clause; a // line (or block-comment line) whose
// accumulated text ends a complete fail-closed statement ends the current
// clause; a continuation // line joins with a space.
func commentClauses(cg *ast.CommentGroup, fset *token.FileSet) []clause {
	var out []clause
	var cur strings.Builder
	var curLine []int

	flush := func() {
		if cur.Len() > 0 {
			out = append(out, clause{text: cur.String(), runeLine: curLine})
		}
		cur.Reset()
		curLine = nil
	}

	for _, c := range cg.List {
		line := fset.Position(c.Slash).Line
		text := c.Text
		if isLineComment(text) && cur.Len() > 0 {
			if startsClause(text) || endsFailClosedAction(cur.String()) {
				flush()
			} else {
				cur.WriteRune(' ')
				curLine = append(curLine, line)
			}
		}
		for i := 0; i < len(text); {
			r, size := utf8.DecodeRuneInString(text[i:])
			if r == '\n' {
				line++
				if cur.Len() > 0 {
					if endsFailClosedAction(cur.String()) {
						flush()
					} else {
						cur.WriteRune(' ')
						curLine = append(curLine, line)
					}
				}
				i += size
				continue
			}
			cur.WriteRune(r)
			curLine = append(curLine, line)
			if isClauseSeparator(r) {
				flush()
				i += size
				continue
			}
			// A space-delimited " / " is a clause separator ("缺前置不挂载 /
			// integrator wires later" is two clauses), while an unspaced
			// "GORM/Valkey" stays one clause (and one phrase).
			if r == '/' && i > 0 && i+1 < len(text) && text[i-1] == ' ' && text[i+1] == ' ' {
				flush()
			}
			i += size
		}
	}
	flush()
	return out
}

// classifyClause classifies one comment clause into a finding, or ok=false when
// the clause carries no wiring marker. A placeholder deferral is checked FIRST:
// if the clause defers the real adapter ("integrator wires later", "ships only
// MemoryStore", "integrator implements ... in-memory store", ...), it is
// Uncovered (or FailClosed when a fail-closed phrase is in the SAME clause) — a
// deferral always beats a "replaces MemoryStore" assertion in the same clause,
// so a contradictory "replaces MemoryStore and the integrator wires the real
// tables later" is surfaced as uncovered, never silently passed as replaced.
// Next, a NEGATED present/past "replaces/replaced MemoryStore" ("never replaces
// MemoryStore") is a deferral and is surfaced Uncovered — it must never be
// silently dropped. Only a non-negated present/past "replaces/replaced
// MemoryStore" with no deferral phrase is classified Replaced.
func classifyClause(file string, c clause) (Finding, bool) {
	if m := firstMatch(c.text, deferralPhrases); m != "" {
		if fm := firstMatch(c.text, failClosedPhrases); fm != "" {
			return Finding{
				File: file, Line: c.lineOf(m), Kind: KindPlaceholder, Marker: m,
				Disposition: DispositionFailClosed,
				Reason:      "dependency missing, fails closed (not mounted): " + fm,
			}, true
		}
		return Finding{
			File: file, Line: c.lineOf(m), Kind: KindPlaceholder, Marker: m,
			Disposition: DispositionUncovered,
			Reason:      "real GORM/Valkey/driver adapter not yet wired (" + m + ")",
		}, true
	}
	if phrase, negated := findReplacedPhrase(c.text); phrase != "" {
		if negated {
			return Finding{
				File: file, Line: c.lineOf(phrase), Kind: KindPlaceholder, Marker: phrase,
				Disposition: DispositionUncovered,
				Reason:      "negated replace: the real adapter is NOT replacing the MemoryStore placeholder yet (" + phrase + ")",
			}, true
		}
		return Finding{
			File: file, Line: c.lineOf(phrase), Kind: KindReplaced, Marker: phrase,
			Disposition: DispositionReplaced,
			Reason:      "real store replaces the MemoryStore placeholder",
		}, true
	}
	// Passive-voice negation: "MemoryStore is never replaced by a GORM store"
	// has no active "replaced MemoryStore" substring but is still a deferral
	// (the MemoryStore is NOT replaced yet) — surfaced Uncovered, never dropped.
	if phrase, ok := passiveNegatedReplace(c.text); ok {
		return Finding{
			File: file, Line: c.lineOf(phrase), Kind: KindPlaceholder, Marker: phrase,
			Disposition: DispositionUncovered,
			Reason:      "negated replace (passive): the MemoryStore placeholder is NOT replaced by the real adapter yet (" + phrase + ")",
		}, true
	}
	return Finding{}, false
}

// passiveNegatedReplace reports the passive negated form — "MemoryStore is
// never replaced by/with a GORM store" — when the clause names MemoryStore and
// carries a negated "replaced by/with". The active negated form is handled by
// findReplacedPhrase; this covers the passive word order where MemoryStore
// precedes the verb and there is no active "replaced MemoryStore" substring.
func passiveNegatedReplace(text string) (string, bool) {
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "memorystore") {
		return "", false
	}
	for _, p := range []string{"replaced by", "replaced with"} {
		idx := strings.Index(lower, p)
		if idx >= 0 && negatedBefore(text, idx) {
			return p, true
		}
	}
	return "", false
}

// findReplacedPhrase returns the first present/past "replaces/replaced
// MemoryStore" phrase in text (phrase-list order) and whether it is negated, or
// ("", false) when none. A negated phrase ("never replaces MemoryStore") is a
// deferral, surfaced by classifyClause as Uncovered rather than dropped.
func findReplacedPhrase(text string) (phrase string, negated bool) {
	lower := strings.ToLower(text)
	for _, p := range replacedPhrases {
		idx := strings.Index(lower, strings.ToLower(p))
		if idx < 0 {
			continue
		}
		return p, negatedBefore(text, idx)
	}
	return "", false
}

// negatedBefore reports whether the phrase starting at idx is negated by a
// negation word in the text immediately preceding it.
func negatedBefore(text string, idx int) bool {
	start := idx - 32
	if start < 0 {
		start = 0
	}
	prefix := strings.ToLower(text[start:idx])
	for _, neg := range replaceNegations {
		if strings.Contains(prefix, neg) {
			return true
		}
	}
	return false
}

// inMemoryCallName returns the callee name when the call constructs an in-memory
// test substitute (NewMemoryStore / NewMapIndex / NewMapCache ...), else "".
func inMemoryCallName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		if inMemoryConstructors[fn.Name] {
			return fn.Name
		}
	case *ast.SelectorExpr:
		if inMemoryConstructors[fn.Sel.Name] {
			return fn.Sel.Name
		}
	}
	return ""
}

// inMemoryNewCall returns a marker for the builtin allocation forms
// new(MemoryStore) / new(demo.MemoryStore) / make([]demo.MemoryStore, 0) /
// make(map[string]demo.MemoryStore) / make(chan demo.MemoryStore), else "".
// The builtin `new`/`make` is an *ast.Ident with Name "new"/"make"; its first
// argument is the type expression.
func inMemoryNewCall(call *ast.CallExpr) string {
	id, ok := call.Fun.(*ast.Ident)
	if !ok || len(call.Args) == 0 {
		return ""
	}
	switch id.Name {
	case "new", "make":
		if name := inMemoryTypeExpr(call.Args[0]); name != "" {
			return id.Name + "(" + name + ")"
		}
	}
	return ""
}

// inMemoryTypeConversion returns the type name when a call is a type conversion
// to an in-memory substitute — (*MemoryStore)(nil), MemoryStore(x),
// (*demo.MemoryStore)(x), ([]demo.MemoryStore)(x) — else "". The conversion's
// Fun is a parenthesised or pointer type, not a plain function/method name.
func inMemoryTypeConversion(call *ast.CallExpr) string {
	// A conversion to an in-memory substitute: (*MemoryStore)(nil),
	// MemoryStore(x), demo.MemoryStore(x), []demo.MemoryStore(x), etc. The Fun is
	// a type expression (ident, selector, or parenthesised/pointer/slice/map/
	// chan type); inMemoryTypeExpr unwraps it to the base type name.
	return inMemoryTypeExpr(call.Fun)
}

// inMemoryTypeName returns the type name when a composite-literal type is an
// in-memory test substitute (MemoryStore{} / MapIndex{} / MapCache{} /
// []MemoryStore{} / map[string]MemoryStore{}), else "".
func inMemoryTypeName(e ast.Expr) string {
	return inMemoryTypeExpr(e)
}

// inMemoryTypeExpr returns the base type name when e is (or wraps, through
// parentheses, pointers, slices/arrays, maps, channels, and generic index
// instantiation) an in-memory test substitute type, else "".
func inMemoryTypeExpr(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.ParenExpr:
		return inMemoryTypeExpr(t.X)
	case *ast.StarExpr:
		return inMemoryTypeExpr(t.X)
	case *ast.SelectorExpr:
		if inMemoryTypes[t.Sel.Name] {
			return t.Sel.Name
		}
	case *ast.Ident:
		if inMemoryTypes[t.Name] {
			return t.Name
		}
	case *ast.ArrayType:
		return inMemoryTypeExpr(t.Elt)
	case *ast.MapType:
		if n := inMemoryTypeExpr(t.Value); n != "" {
			return n
		}
		return inMemoryTypeExpr(t.Key)
	case *ast.ChanType:
		return inMemoryTypeExpr(t.Value)
	case *ast.IndexExpr:
		if n := inMemoryTypeExpr(t.X); n != "" {
			return n
		}
		return inMemoryTypeExpr(t.Index)
	case *ast.IndexListExpr:
		if n := inMemoryTypeExpr(t.X); n != "" {
			return n
		}
		for _, idx := range t.Indices {
			if n := inMemoryTypeExpr(idx); n != "" {
				return n
			}
		}
	}
	return ""
}

// firstMatch returns the first phrase (case-insensitive) present in text, else "".
func firstMatch(text string, phrases []string) string {
	lower := strings.ToLower(text)
	for _, p := range phrases {
		if strings.Contains(lower, strings.ToLower(p)) {
			return p
		}
	}
	return ""
}
