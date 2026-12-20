package dbslowqueries

import (
	"regexp"
	"strings"
)

// Fingerprint normalizes a statement into its v11 fingerprint: collapse
// whitespace, replace single/double-quoted string literals and numeric literals
// with `?`, then collapse `IN (?, ?, …)` into `IN (?)`.
//
// Go's regexp (RE2) has no `\b` word-boundary escape, so the literal steps are
// implemented with explicit boundary checks instead of `\b\d+…\b`, preserving
// the exact v11 semantics (a digit inside an identifier such as `table2` is
// never replaced, only standalone numeric literals).
func Fingerprint(sql string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(sql)), " ")
	s = singleQuotedRe.ReplaceAllString(s, "?")
	s = doubleQuotedRe.ReplaceAllString(s, "?")
	s = replaceNumberLiterals(s)
	s = collapseInLists(s)
	return s
}

var (
	// singleQuotedRe matches a single-quoted string literal including
	// backslash-escaped characters (v11 `/'(?:[^'\\]|\\.)*'/`).
	singleQuotedRe = regexp.MustCompile(`'(?:[^'\\]|\\.)*'`)
	// doubleQuotedRe matches a double-quoted string literal (v11
	// `/"(?:[^"\\]|\\.)*"/`).
	doubleQuotedRe = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	// numberRe matches a numeric literal candidate (v11 `\d+(?:\.\d+)?`);
	// word boundaries are enforced manually in replaceNumberLiterals.
	numberRe = regexp.MustCompile(`\d+(?:\.\d+)?`)
	// inListRe matches `IN (?, ?, …)` for the fold step (v11
	// `/\bIN \(\?(?:, \?)+\)/i`); the leading word boundary is enforced
	// manually in collapseInLists.
	inListRe = regexp.MustCompile(`(?i)IN \(\?(?:, \?)+\)`)
	// intoOutfileDumpfileRe matches `INTO OUTFILE` / `INTO DUMPFILE` across
	// any whitespace (v11 `/\bINTO\s+(?:OUTFILE|DUMPFILE)\b/i`). The word
	// boundaries are intentionally omitted so the guard errs toward rejecting
	// more (fail closed); a prefix like `OUTFILES` still rejects, which is safe.
	intoOutfileDumpfileRe = regexp.MustCompile(`(?i)INTO\s+(?:OUTFILE|DUMPFILE)`)
)

// replaceNumberLiterals replaces standalone numeric literals with `?`, honoring
// the PCRE `\b` word-boundary semantics: a match is replaced only when neither
// neighbor is a word character ([A-Za-z0-9_]).
func replaceNumberLiterals(s string) string {
	matches := numberRe.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		if start > 0 && isWordChar(s[start-1]) {
			continue
		}
		if end < len(s) && isWordChar(s[end]) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString("?")
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// collapseInLists folds `IN (?, ?, …)` into `IN (?)`, skipping a match whose
// leading "IN" is part of a larger identifier (e.g. `JOIN (?, ?)`), replicating
// the `\b` before `IN` in v11.
func collapseInLists(s string) string {
	matches := inListRe.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		if start > 0 && isWordChar(s[start-1]) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString("IN (?)")
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// isWordChar reports whether c is a PCRE word character ([A-Za-z0-9_]).
func isWordChar(c byte) bool {
	return c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}
