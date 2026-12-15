package category

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// allowedKeys is the top-level write whitelist, mirroring v11
// LiveCategoryService::ALLOWED_TOP_LEVEL_KEYS. Any other key (pid, mid, id,
// hits, ...) is rejected with validation_failed.
var allowedKeys = map[string]struct{}{
	"name": {}, "en": {}, "pic": {}, "sort": {}, "status": {},
}

// Decode validates a raw category write payload (a JSON object) and returns the
// present, guarded fields as a Patch. Rules mirror v11
// LiveCategoryService::assertNoUnknownKeys / mergeGuardedString /
// assertGuardedString / mergeUint / the status check / resolveEn's guarded
// input:
//
//   - raw must be a JSON object (v11 decodes the request body into a PHP
//     associative array); an empty object is a valid "all fields absent" patch;
//   - only the keys name/en/pic/sort/status are allowed;
//   - name/en/pic must be strings trimmed with PHP's default charlist
//     (`" \t\n\r\0\x0B"`), at most their column width in runes (mb_strlen) and
//     free of format/control characters; name additionally must be non-blank;
//   - pic, when non-empty, must carry an ImageSchemes scheme (the judgement is
//     shared with v11 UrlSchemeGuard via sources.IsAllowedScheme);
//   - sort/status must satisfy ConcernsStrictIntegers::strictUint (a native
//     non-negative JSON integer or a digit-string without a leading zero) and
//     be within their ranges (sort ≤ 65535, status ≤ 1).
//
// The empty/absent handling and defaults (name required, en slug fallback,
// sort=0/status=1 on create) are applied by Service.save, not here.
func Decode(raw json.RawMessage) (Patch, error) {
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return Patch{}, &ValidationError{Code: CodeValidationFailed}
	}
	for k := range obj {
		if _, ok := allowedKeys[k]; !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
	}

	var p Patch
	if rawName, ok := obj["name"]; ok {
		name, err := guardedString(rawName, NameMaxLength)
		if err != nil || name == "" {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Name = &name
	}
	if rawEn, ok := obj["en"]; ok {
		en, err := guardedString(rawEn, EnMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.En = &en
	}
	if rawPic, ok := obj["pic"]; ok {
		pic, err := guardedString(rawPic, PicMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		if pic != "" && !sources.IsAllowedScheme(pic, ImageSchemes) {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Pic = &pic
	}
	if rawSort, ok := obj["sort"]; ok {
		sortVal, ok := strictUint(rawSort, SortMax)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Sort = &sortVal
	}
	if rawStatus, ok := obj["status"]; ok {
		statusVal, ok := strictUint(rawStatus, 1)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		st := uint8(statusVal)
		p.Status = &st
	}
	return p, nil
}

// phpTrimChars is PHP trim()'s default character list, matching v11's
// assertGuardedString trim. It deliberately excludes Unicode whitespace and
// form feed (\f): a trailing \f is left in place and then rejected by
// hasDisallowedChar, and U+3000/zwsp ending characters are preserved.
const phpTrimChars = " \t\n\r\x00\x0B"

// guardedString mirrors v11 assertGuardedString: the raw value must be a
// non-null JSON string, trimmed with PHP's default charlist, at most maxRunes
// runes (mb_strlen) and free of format/control characters. It returns the
// trimmed value. The non-empty requirement for name is enforced by the caller.
func guardedString(raw json.RawMessage, maxRunes int) (string, error) {
	if isJSONNull(raw) {
		return "", errors.New("must be a string")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("must be a string")
	}
	s = strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(s) > maxRunes {
		return "", errors.New("string too long")
	}
	if hasDisallowedChar(s) {
		return "", errors.New("disallowed character")
	}
	return s, nil
}

// strictUint mirrors v11 ConcernsStrictIntegers::strictUint plus a max cap: a
// native non-negative JSON integer (a bare digit sequence — no '.', 'e'/'E',
// '-', leading '+'), or a digit-only JSON string without a leading zero ("0"
// itself is allowed), within [0, max]. Rejected shapes: floats, exponent forms,
// negatives, booleans, null, empty strings, leading-zero strings and non-digit
// strings.
func strictUint(raw json.RawMessage, max uint32) (uint32, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	switch t[0] {
	case '"':
		s, err := strconv.Unquote(string(t))
		if err != nil {
			return 0, false
		}
		return digitsUint(s, max)
	case '-', '.', '+':
		return 0, false
	default:
		if !isDigits(string(t)) {
			return 0, false
		}
		v, err := strconv.ParseUint(string(t), 10, 64)
		if err != nil || v > uint64(max) {
			return 0, false
		}
		return uint32(v), true
	}
}

// digitsUint validates a digit-only string form (v11 strictUint's string
// branch): non-empty, every byte ASCII '0'-'9', no leading zero unless the
// whole value is "0", and within [0, max].
func digitsUint(s string, max uint32) (uint32, bool) {
	if s == "" || !isDigits(s) {
		return 0, false
	}
	if s != "0" && s[0] == '0' {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil || v > uint64(max) {
		return 0, false
	}
	return uint32(v), true
}

// decodeJSONObject decodes raw as a JSON object, rejecting arrays, null and any
// non-object shape. An empty object is accepted (a valid "no fields" patch).
func decodeJSONObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit
// (PHP ctype_digit on the single-byte-safe subset used here).
func isDigits(s string) bool {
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

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}
