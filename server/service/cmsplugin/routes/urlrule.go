package routes

import (
	"regexp"
	"strconv"
	"strings"
)

// This file implements the reverse-resolution half of v11 UrlRuleTemplate, the
// pure string engine used by PluginRouteService::coreConflicts() to detect
// whether a plugin route path can be resolved by a configured url_rule
// pseudo-static template. Only isValidTemplate() and parse() are needed here —
// build() (forward rendering) is a separate concern outside route validation.
//
// Placeholders are {name} with name drawn from the fixed whitelist
// id/en/type_id/type_en/year/month/day/page/sid/nid. A valid template starts
// with "/", is not exactly "/", has no "..", "//", "?", "#", keeps its charset
// to [A-Za-z0-9_.-/{}], allows at most one placeholder per segment (or the
// multi-placeholder form of v10 rewrites), forbids duplicate placeholders, and
// accepts a single trailing "/" (suffix_hide) or an optional trailing {page}
// segment. parse() returns whether a concrete path reverse-resolves to valid
// placeholder values; it never guesses.

var (
	// placeholderRe matches a single {name} token with no nested braces.
	placeholderRe = regexp.MustCompile(`\{([^{}]*)\}`)
	// templateCharsetRe bounds the whole template to safe path characters
	// plus braces.
	templateCharsetRe = regexp.MustCompile(`^[A-Za-z0-9_.\-/{}]+$`)
	// aliasRe is the value charset for en/type_en aliases.
	aliasRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// placeholders is the fixed placeholder whitelist (v11 UrlRuleTemplate::PLACEHOLDERS).
var placeholders = map[string]bool{
	"id": true, "en": true, "type_id": true, "type_en": true, "year": true,
	"month": true, "day": true, "page": true, "sid": true, "nid": true,
}

// isValidTemplate reports whether t is a structurally valid url_rule template.
func isValidTemplate(t string) bool {
	if t == "" || t[0] != '/' || t == "/" {
		return false
	}
	if strings.Contains(t, "..") || strings.Contains(t, "//") ||
		strings.Contains(t, "?") || strings.Contains(t, "#") {
		return false
	}
	if !templateCharsetRe.MatchString(t) {
		return false
	}
	segs := strings.Split(t, "/")
	seen := make(map[string]bool)
	last := len(segs) - 1
	for i, seg := range segs {
		if (i == 0 || i == last) && seg == "" {
			continue // leading "/" and trailing "/" produce empty edge segments
		}
		if !isValidSegment(seg, seen) {
			return false
		}
	}
	return true
}

func isValidSegment(seg string, seen map[string]bool) bool {
	matches := placeholderRe.FindAllStringSubmatch(seg, -1)
	if len(matches) > 1 {
		return isValidMultiSegment(seg, seen)
	}
	if len(matches) == 1 {
		name := matches[0][1]
		if !placeholders[name] || seen[name] {
			return false
		}
		seen[name] = true
	}
	stripped := placeholderRe.ReplaceAllString(seg, "")
	return !strings.Contains(stripped, "{") && !strings.Contains(stripped, "}")
}

// isValidMultiSegment validates the v10 multi-placeholder segment form: names
// must be whitelisted and unique, at most one alias (en/type_en), the literals
// between placeholders must be non-empty and contain a non-digit character,
// and no residual braces may remain.
func isValidMultiSegment(seg string, seen map[string]bool) bool {
	names, literals, ok := splitSegment(seg)
	if !ok {
		return false
	}
	aliases := 0
	for _, name := range names {
		if !placeholders[name] || seen[name] {
			return false
		}
		seen[name] = true
		if name == "en" || name == "type_en" {
			aliases++
		}
	}
	if aliases > 1 {
		return false
	}
	for _, lit := range literals[1 : len(literals)-1] {
		if lit == "" || isAllDigits(lit) {
			return false
		}
	}
	for _, lit := range literals {
		if strings.Contains(lit, "{") || strings.Contains(lit, "}") {
			return false
		}
	}
	return true
}

// splitSegment splits a segment into interleaved literals and placeholder
// names: literals[0] {names[0]} literals[1] ... {names[k]} literals[k].
func splitSegment(seg string) (names []string, literals []string, ok bool) {
	idxs := placeholderRe.FindAllStringSubmatchIndex(seg, -1)
	if len(idxs) == 0 {
		return nil, nil, false
	}
	cursor := 0
	for _, m := range idxs {
		literals = append(literals, seg[cursor:m[0]])
		names = append(names, seg[m[2]:m[3]])
		cursor = m[1]
	}
	literals = append(literals, seg[cursor:])
	return names, literals, true
}

// matchesTemplate reports whether path reverse-resolves against a valid
// template. It is the Go counterpart of UrlRuleTemplate::parse() != null.
func matchesTemplate(template, path string) bool {
	if !isValidTemplate(template) {
		return false
	}
	tsegs := strings.Split(template, "/")
	psegs := strings.Split(path, "/")

	if hasOptionalTrailingPage(template) && len(psegs) == len(tsegs)-1 {
		return parseSegments(tsegs[:len(tsegs)-1], psegs) != nil
	}
	if len(tsegs) != len(psegs) {
		return false
	}
	return parseSegments(tsegs, psegs) != nil
}

// parseSegments matches template segments against path segments, returning the
// placeholder values on success or nil on any mismatch.
func parseSegments(tsegs, psegs []string) map[string]string {
	result := make(map[string]string)
	for i, tseg := range tsegs {
		pseg := psegs[i]
		if i == 0 && tseg == "" {
			if pseg != "" {
				return nil
			}
			continue
		}
		vals := parseSegment(tseg, pseg)
		if vals == nil {
			return nil
		}
		for name, v := range vals {
			result[name] = v
		}
	}
	return result
}

// parseSegment matches a single template segment against a path segment. A
// nil return means no match; an empty (non-nil) map means a literal match.
func parseSegment(tseg, pseg string) map[string]string {
	matches := placeholderRe.FindAllStringSubmatch(tseg, -1)
	if len(matches) > 1 {
		return parseMultiSegment(tseg, pseg)
	}
	if len(matches) != 1 {
		if tseg == pseg {
			return map[string]string{}
		}
		return nil
	}
	name := matches[0][1]
	whole := matches[0][0]
	idx := strings.Index(tseg, whole)
	prefix := tseg[:idx]
	suffix := tseg[idx+len(whole):]

	if !strings.HasPrefix(pseg, prefix) || !strings.HasSuffix(pseg, suffix) {
		return nil
	}
	// A path shorter than prefix+suffix cannot fit a non-empty capture; guard the
	// slice so overlapping prefix/suffix (e.g. template "a{id}a", path "a") does
	// not panic. PHP's anchored regex simply fails to match in this case.
	if len(pseg) < len(prefix)+len(suffix) {
		return nil
	}
	middle := pseg[len(prefix) : len(pseg)-len(suffix)]
	if middle == "" {
		return nil // (.+) requires at least one character
	}
	if !decodeValue(name, middle) {
		return nil
	}
	return map[string]string{name: middle}
}

// parseMultiSegment reverse-resolves a multi-placeholder segment by anchoring
// the literals and capturing each placeholder with its value charset.
func parseMultiSegment(tseg, pseg string) map[string]string {
	names, literals, ok := splitSegment(tseg)
	if !ok {
		return nil
	}
	var b strings.Builder
	b.WriteString("^")
	b.WriteString(regexp.QuoteMeta(literals[0]))
	for i, name := range names {
		b.WriteString("(")
		b.WriteString(captureFor(name))
		b.WriteString(")")
		b.WriteString(regexp.QuoteMeta(literals[i+1]))
	}
	b.WriteString("$")

	m := regexp.MustCompile(b.String()).FindStringSubmatch(pseg)
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(names))
	for i, name := range names {
		if !decodeValue(name, m[i+1]) {
			return nil
		}
		out[name] = m[i+1]
	}
	return out
}

func captureFor(name string) string {
	switch name {
	case "year":
		return `\d{4}`
	case "month", "day":
		return `\d{2}`
	case "en", "type_en":
		return `[A-Za-z0-9_-]+`
	default:
		return `\d+`
	}
}

// decodeValue enforces the canonical value shape of a placeholder (leading
// zero / fixed width / charset / range rules), mirroring v11 decodeValue().
func decodeValue(name, raw string) bool {
	switch name {
	case "id", "type_id", "page":
		return decodeCanonicalInt(raw, 1)
	case "sid", "nid":
		return decodeCanonicalInt(raw, 0)
	case "year":
		return decodeFixedWidthInt(raw, 4, 0, 9999)
	case "month":
		return decodeFixedWidthInt(raw, 2, 1, 12)
	case "day":
		return decodeFixedWidthInt(raw, 2, 1, 31)
	case "en", "type_en":
		return aliasRe.MatchString(raw)
	default:
		return false
	}
}

// decodeCanonicalInt accepts a variable-width unsigned decimal with no leading
// zeros ("0" itself is allowed) and a lower bound.
func decodeCanonicalInt(raw string, min uint64) bool {
	if raw == "" || !isAllDigits(raw) {
		return false
	}
	if len(raw) > 1 && raw[0] == '0' {
		return false
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return false
	}
	return v >= min
}

func decodeFixedWidthInt(raw string, width, min, max int) bool {
	if len(raw) != width || !isAllDigits(raw) {
		return false
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return false
	}
	return v >= min && v <= max
}

func hasOptionalTrailingPage(template string) bool {
	segs := strings.Split(template, "/")
	return segs[len(segs)-1] == "{page}"
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
