package playerconfig

import (
	"regexp"
	"strings"
)

// Column/behaviour bounds mirroring v11 ConcernsCodeDictionary and the three
// dictionary table DDLs.
const (
	// maxSort is the sort column width (smallint unsigned, 0..65535).
	maxSort = 65535
	// maxCodes is the batch list cap (delete/batch/batch-delete/sorts).
	maxCodes = 1000
)

// codePattern is v11 ConcernsCodeDictionary::CODE_PATTERN: the dictionary code
// is 1..30 of [A-Za-z0-9_-] (it appears in the /player/{code}.js route path).
var codePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)

// IsValidCode reports whether code matches the dictionary code pattern. It is
// the pure form of the pattern used by normalizeCode / normalizePathCode.
func IsValidCode(code string) bool { return codePattern.MatchString(code) }

// normalizeCodeLenient is v11 ConcernsCodeDictionary::normalizeCodeLenient: PHP
// trim() (default ASCII charlist), then a purely numeric code gets a trailing
// underscore appended (the digit-code convention also used by v10). It performs no pattern
// validation — whether the result must then match CODE_PATTERN is the caller's
// call (normalizeCode 422, normalizePathCode 404, normalizeCodes never).
func normalizeCodeLenient(raw string) string {
	code := strings.Trim(raw, phpTrimChars)
	if code != "" && allDigits(code) {
		code += "_"
	}
	return code
}

// normalizeCode normalizes a request-body code (create/import target, or the
// code key inside an update body) and enforces the pattern: a non-conforming
// code is this submission's own problem, so it fails with ErrValidationFailed
// (422). It is v11 ConcernsCodeDictionary::normalizeCode.
func normalizeCode(raw string) (string, error) {
	code := normalizeCodeLenient(raw)
	if !codePattern.MatchString(code) {
		return "", ErrValidationFailed
	}
	return code, nil
}

// normalizePathCode normalizes a URL-path code (show/update/export) and maps a
// non-conforming code to ErrNotFound (404) — an ill-formed path code is the
// same thing as "no such row" (v11 ConcernsCodeDictionary::normalizePathCode,
// second-round audit point 6).
func normalizePathCode(raw string) (string, error) {
	code := normalizeCodeLenient(raw)
	if !codePattern.MatchString(code) {
		return "", ErrNotFound
	}
	return code, nil
}

// normalizeCodes normalizes a batch code list (delete / batch / batch-delete /
// sorts-adjacent). Each element must be a non-empty string; elements are
// normalized leniently (no pattern check — a malformed element simply matches
// nothing in the store, the same as "does not exist") and de-duplicated
// case-insensitively (mb_strtolower), preserving first-seen order. It mirrors
// v11 ConcernsCodeDictionary::normalizeCodes.
func normalizeCodes(codes []string) ([]string, error) {
	if len(codes) == 0 {
		return nil, ErrValidationFailed
	}
	seen := make(map[string]struct{}, len(codes))
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		if code == "" {
			return nil, ErrValidationFailed
		}
		normalized := normalizeCodeLenient(code)
		key := strings.ToLower(normalized)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, normalized)
	}
	return out, nil
}

// assertCodeUnchanged mirrors v11 ConcernsCodeDictionary::assertCodeUnchanged:
// when the update body carries a code key, it must denote the same resource as
// the path code after both are normalized and compared case-insensitively (the
// code column collation is case-insensitive). A genuinely different code fails
// with ErrValidationFailed (code is primary-key semantics, never updated via
// UPDATE). A non-conforming submitted code also fails 422 (the strict
// normalizeCode), not the path-side 404.
func assertCodeUnchanged(pathCode string, data map[string]any) error {
	raw, present := data["code"]
	if !present {
		return nil
	}
	s, ok := raw.(string)
	if !ok {
		return ErrValidationFailed
	}
	submitted, err := normalizeCode(s)
	if err != nil {
		return err
	}
	if !strings.EqualFold(submitted, pathCode) {
		return ErrValidationFailed
	}
	return nil
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit.
func allDigits(s string) bool {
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
