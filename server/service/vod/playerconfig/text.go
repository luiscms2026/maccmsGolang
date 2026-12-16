package playerconfig

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// maxOptionTextLength is v11 ConcernsCodeDictionary::OPTIONS_TEXT_MAX_LENGTH
// (options 内单个字符串字段的长度上限).
const maxOptionTextLength = 255

// maxJSLength is the byte cap of options.js (256 KiB, byte count not rune count).
const maxJSLength = 262144

// parseURLPattern is v11 ConcernsCodeDictionary::assertParseUrl: empty string or
// an absolute http(s) URL with no trailing whitespace. It rejects //evil,
// /evil and trailing-newline bypasses.
var parseURLPattern = regexp.MustCompile(`^($|https?://\S+$)`)

// assertText mirrors v11 ConcernsCodeDictionary::assertText: the value must be
// a string, at most maxLength runes (mb_strlen), and free of disallowed format
// characters (FormatCharGuard::hasDisallowedChar).
func assertText(value any, maxLength int) (string, error) {
	s, ok := value.(string)
	if !ok || utf8.RuneCountInString(s) > maxLength {
		return "", ErrValidationFailed
	}
	if hasDisallowedChar(s) {
		return "", ErrValidationFailed
	}
	return s, nil
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (\x00-\x1F) and DEL (\x7F), Unicode line/paragraph separators
// U+2028/U+2029, and the Unicode Cf (Format) category — except the three
// explicitly allowed code points U+200C (ZWNJ), U+200D (ZWJ) and U+00AD (soft
// hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r == 0x200C || r == 0x200D || r == 0x00AD {
			continue
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

// assertJS mirrors v11 ConcernsCodeDictionary::assertJs: the value must be a
// string of at most 256 KiB (byte count, not rune count — JS is a binary text
// asset and does not go through FormatCharGuard).
func assertJS(value any) (string, error) {
	s, ok := value.(string)
	if !ok || len(s) > maxJSLength {
		return "", ErrValidationFailed
	}
	return s, nil
}

// assertParseURL mirrors v11 ConcernsCodeDictionary::assertParseUrl: empty
// string or an absolute http(s) URL.
func assertParseURL(value string) error {
	if !parseURLPattern.MatchString(value) {
		return ErrValidationFailed
	}
	return nil
}

// assertFlag mirrors v11 ConcernsCodeDictionary::assertFlag: accepts 0/1 as a
// Go int, a JSON integral number (float64), or the string "0"/"1", and returns
// the int. JSON numbers decode to float64 in Go, so integral float64 values are
// accepted as the Go equivalent of PHP's native int.
func assertFlag(value any) (int, error) {
	switch t := value.(type) {
	case int:
		if t == 0 || t == 1 {
			return t, nil
		}
	case float64:
		if t == math.Trunc(t) && (t == 0 || t == 1) {
			return int(t), nil
		}
	case string:
		if t == "0" {
			return 0, nil
		}
		if t == "1" {
			return 1, nil
		}
	}
	return 0, ErrValidationFailed
}

// strictUint mirrors the strict non-negative integer rules shared by
// ConcernsStrictIntegers::strictUint and uintIfPresent: a Go int/int64/uint, a
// JSON integral number (float64), or a digit string without a leading zero
// ("0" itself excepted). It returns the int value.
func strictUint(value any) (int, bool) {
	switch t := value.(type) {
	case int:
		return t, t >= 0
	case int64:
		return int(t), t >= 0
	case uint:
		return int(t), true
	case float64:
		// Accept only integral, non-negative, exactly-representable values; the
		// caller's min/max range check then applies (uintField / updateSorts).
		if t == math.Trunc(t) && t >= 0 && t < 1<<53 {
			return int(t), true
		}
	case string:
		if t != "" && allDigits(t) && (t == "0" || t[0] != '0') {
			n, err := strconv.Atoi(t)
			if err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

// uintField reads data[key] as a strict non-negative integer in [min,max], or
// returns def when the key is absent. A present but non-conforming value fails
// with ErrValidationFailed (mirroring uintIfPresent).
func uintField(data map[string]any, key string, def, min, max int) (int, error) {
	raw, present := data[key]
	if !present {
		return def, nil
	}
	v, ok := strictUint(raw)
	if !ok || v < min || v > max {
		return 0, ErrValidationFailed
	}
	return v, nil
}

// stringField reads data[key] as a string, or returns (def, false) when the key
// is absent. A present non-string value fails with ErrValidationFailed
// (mirroring stringIfPresent / trimmedStringIfPresent's type check).
func stringField(data map[string]any, key string) (string, bool, error) {
	raw, present := data[key]
	if !present {
		return "", false, nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", false, ErrValidationFailed
	}
	return s, true, nil
}

// trimmedTextField reads data[key] as a string, trims it (PHP trim), and applies
// assertText (length + format char). An absent key yields "". A present
// non-string fails 422.
func trimmedTextField(data map[string]any, key string, maxLength int) (string, error) {
	s, present, err := stringField(data, key)
	if err != nil || !present {
		return "", err
	}
	return assertText(strings.Trim(s, phpTrimChars), maxLength)
}
