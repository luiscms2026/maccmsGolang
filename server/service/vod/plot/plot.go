// Package plot implements the D02 「剧情分集排序和输入校验」 slice for the
// plots field of the vod write path (v11 VodService::normalizePlots,
// app/common/service/VodService.php:1006).
//
// It owns exactly the rules named in the task — input validation and the
// canonical episode (nid) ordering — and nothing else. It is a pure,
// self-contained slice with no database, cache or network: it turns the raw
// plots JSON field value into a validated, normalized []Plot whose NID is
// assigned sequentially from 1 in input order, exactly as v11 normalizePlots
// does, and which the persistence layer writes verbatim (v11 writePlots).
//
// Unlike play/download sources, a plot entry never carries an explicit nid:
// the request schema rejects any key other than name/detail, so nid is always
// generated here (v11 AdminVodHttpTest asserts that submitting {"nid":1} is a
// 422 unknown-key failure). The read side orders rows by nid ASC; Sort mirrors
// that canonical order for rows loaded from storage. The vod.has_plot flag is
// derived by the save owner from HasPlot.
//
// All failures map to the single machine code validation_failed, the same code
// v11 uses here.
package plot

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// CodeValidationFailed is the generic 422 machine code for every rejection
	// in this slice (v11 ErrorCode::ValidationFailed).
	CodeValidationFailed = "validation_failed"

	// MaxPlots is MAX_PLOTS: the cap on the number of plot entries in one
	// request (v11 VodService::MAX_PLOTS).
	MaxPlots = 5000

	// MaxNameRunes is the multibyte (rune) length cap of a plot name
	// (vod_plot.name varchar(255), checked with mb_strlen in v11).
	MaxNameRunes = 255

	// MaxDetailBytes is the byte length cap of a plot detail
	// (vod_plot.detail mediumtext, checked with strlen in v11).
	MaxDetailBytes = 16777215
)

// Plot is one normalized episode plot. NID is assigned sequentially from 1 in
// input order (v11 normalizePlots); it is never read from the request.
type Plot struct {
	NID    int
	Name   string
	Detail string
}

// ValidationError is a structured plots-validation failure. Code is always
// CodeValidationFailed for this slice (v11 normalizes every rule here to the
// same 422 code).
type ValidationError struct {
	Code string
}

func (e *ValidationError) Error() string { return e.Code }

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Code
	}
	return ""
}

// plotKeys are the only allowed keys on a plot entry (v11 normalizePlots).
// Note nid is deliberately absent: it is generated, never submitted.
var plotKeys = map[string]struct{}{
	"name": {}, "detail": {},
}

// NormalizePlotList validates and normalizes one raw plots field value (a JSON
// array of plot objects). Rules mirror v11 normalizePlots:
//
//   - raw must be a JSON array (a PHP list); null, a non-empty object or a
//     scalar is validation_failed. An empty JSON object is accepted as an
//     empty list because v11 decodes JSON into PHP arrays, where {} and [] both
//     become [];
//   - at most MaxPlots entries, otherwise validation_failed;
//   - each entry must be a JSON object (a PHP associative array); an array,
//     an empty object (which decodes to PHP [] and array_is_list([]) is true),
//     null or a scalar entry is a validation_failed;
//   - the only allowed keys are name and detail, otherwise validation_failed;
//   - name is optional (absent means ""), must be a non-null string, trimmed,
//     at most MaxNameRunes runes and free of format/control characters;
//   - detail is optional (absent means ""), must be a non-null string of at
//     most MaxDetailBytes bytes, kept verbatim (no trim or format guard);
//   - NID is assigned sequentially from 1 in input order.
//
// The result preserves input order; Sort obtains the nid-ascending read shape.
func NormalizePlotList(raw json.RawMessage) ([]Plot, error) {
	entries, err := decodeJSONArray(raw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	if len(entries) > MaxPlots {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	plots := make([]Plot, len(entries))
	for i, entryRaw := range entries {
		obj, err := decodeJSONObject(entryRaw)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		for k := range obj {
			if _, ok := plotKeys[k]; !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
		}

		name, err := guardedName(obj)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		detail, err := rawDetail(obj)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}

		plots[i] = Plot{NID: i + 1, Name: name, Detail: detail}
	}
	return plots, nil
}

// Sort reorders plots into the canonical read shape v11 loadPlots produces via
// ORDER BY nid ASC. NormalizePlotList already emits nid in ascending order;
// Sort is provided for rows loaded from storage (which may carry gaps) and
// mirrors the read query exactly. It mutates plots in place and is stable for
// equal keys.
func Sort(plots []Plot) {
	sort.SliceStable(plots, func(i, j int) bool { return plots[i].NID < plots[j].NID })
}

// HasPlot mirrors the save owner's derivation
// ($attributes['has_plot'] = $plots === [] ? 0 : 1). The persistence slice sets
// vod.has_plot from this instead of re-deriving the rule.
func HasPlot(plots []Plot) bool { return len(plots) > 0 }

// phpTrimChars is PHP trim()'s default character list, matching v11's
// assertGuardedString trim. It deliberately excludes Unicode whitespace and
// form feed (\f): e.g. a trailing \f is left in place and then rejected by
// FormatCharGuard, and U+3000/zwsp ending characters are preserved.
const phpTrimChars = " \t\n\r\x00\x0B"

// guardedName mirrors v11 presentOrDefault + assertGuardedString for the name
// key: absent means ""; present must be a non-null string, trimmed with PHP's
// default charlist, at most MaxNameRunes runes and free of format/control
// characters.
func guardedName(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["name"]
	if !ok {
		return "", nil
	}
	if isJSONNull(raw) {
		return "", errors.New("name must be a string")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	s = strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(s) > MaxNameRunes {
		return "", errors.New("name too long")
	}
	if hasDisallowedChar(s) {
		return "", errors.New("name has disallowed character")
	}
	return s, nil
}

// rawDetail mirrors v11 presentOrDefault + is_string/strlen for the detail key:
// absent means ""; present must be a non-null string no longer than
// MaxDetailBytes bytes. Unlike name it is neither trimmed nor format-guarded —
// v11 keeps the plot body verbatim.
func rawDetail(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["detail"]
	if !ok {
		return "", nil
	}
	if isJSONNull(raw) {
		return "", errors.New("detail must be a string")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	if len(s) > MaxDetailBytes {
		return "", errors.New("detail too long")
	}
	return s, nil
}

// jsonString decodes raw as a JSON string, rejecting every non-string shape.
func jsonString(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("must be a string")
	}
	return s, nil
}

// decodeJSONArray decodes raw as a JSON array. Unlike a bare json.Unmarshal
// into []json.RawMessage, it rejects null (which would otherwise decode to an
// empty slice) and any non-array shape. An empty JSON object is accepted as
// empty because v11's PHP request decoding turns {} into [] (a PHP list); a
// non-empty object becomes an associative array and is rejected.
func decodeJSONArray(raw json.RawMessage) ([]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return nil, errors.New("not a JSON array")
	}
	switch t[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(t, &items); err != nil {
			return nil, err
		}
		return items, nil
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(t, &obj); err != nil {
			return nil, err
		}
		if len(obj) == 0 {
			return []json.RawMessage{}, nil
		}
		return nil, errors.New("not a JSON array")
	default:
		return nil, errors.New("not a JSON array")
	}
}

// decodeJSONObject decodes raw as a JSON object, rejecting arrays and null.
// An empty JSON object is rejected too: v11 decodes it to PHP [] and
// array_is_list([]) is true, so normalizePlots treats such an entry as an
// invalid list rather than an associative array.
func decodeJSONObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, errors.New("empty object is a PHP list")
	}
	return m, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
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
