package alert

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file holds the v11 AlertRuleService::buildAttributes validation
// primitives, mirroring ConcernsStrictIntegers / FormatCharGuard and the
// field-by-field bounds. The raw request body is a map[string]any where JSON
// numbers are decoded with json.Decoder.UseNumber(), so "5" (int) stays
// distinguishable from "5.0" (float) and "5" (string) — exactly the
// int/float/string distinction PHP json_decode preserves.

// strictUint mirrors ConcernsStrictIntegers::strictUint: accepts a non-negative
// integer (a Go int/int64, or a json.Number that is a pure-digit string
// without a leading zero except "0"). Floats, "1.5", "1e3", "1abc", negatives
// and empty strings are all rejected.
func strictUint(v any) (int, bool) {
	switch t := v.(type) {
	case json.Number:
		s := t.String()
		if !isDigits(s) || (len(s) > 1 && s[0] == '0') {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		return int(n), true
	case int:
		if t < 0 {
			return 0, false
		}
		return t, true
	case int64:
		if t < 0 {
			return 0, false
		}
		return int(t), true
	default:
		return 0, false
	}
}

// isDigits reports whether s is a non-empty ASCII digit string.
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

// parseThreshold mirrors the v11 threshold check: int/float/numeric-string,
// finite, |v| <= MaxAbsThreshold.
func parseThreshold(v any) (float64, error) {
	var f float64
	switch t := v.(type) {
	case json.Number:
		var err error
		f, err = t.Float64()
		if err != nil {
			return 0, wrapValidation("threshold must be numeric")
		}
	case int:
		f = float64(t)
	case int64:
		f = float64(t)
	case float64:
		f = t
	case string:
		var err error
		f, err = strconv.ParseFloat(t, 64)
		if err != nil {
			return 0, wrapValidation("threshold must be numeric")
		}
	default:
		return 0, wrapValidation("threshold must be numeric")
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > MaxAbsThreshold {
		return 0, wrapValidation("threshold out of range")
	}
	return f, nil
}

// assertText mirrors v11 assertText: trim, then bound the rune length and
// reject control/format characters.
func assertText(value string, maxLen int) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > maxLen || hasDisallowedChar(value) {
		return "", wrapValidation("text field invalid")
	}
	return value, nil
}

// isJSONArrayOrObject reports whether s is valid JSON decoding to an array or
// object (v11 is_array(json_decode($detectParam, true))).
func isJSONArrayOrObject(s string) bool {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return false
	}
	switch v.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}
