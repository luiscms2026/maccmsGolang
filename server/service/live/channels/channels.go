// Package channels implements the D13 「频道线路排序空档校验」 slice for the
// urls field of the live write path (v11 LiveService::normalizeUrls,
// app/common/service/LiveService.php:286-337).
//
// It owns exactly the rules named in the task — input validation and the
// gap-preserving sort allocation for live_url rows — and nothing else. It is a
// pure, self-contained slice with no database, cache or network: it turns a raw
// urls JSON field value into a validated, normalized []URL the persistence
// layer writes verbatim (v11 writeUrls), and it does not touch storage.
//
// sort is optional per entry; when present it must be a native JSON integer
// (a JSON number with no fraction/exponent — the JSON string "1" is rejected),
// within [1, MaxSort], and unique within the batch. Missing values are filled
// by the shared gap-preserving allocator (server/service/vod/sources) so a
// batch with gaps keeps its gaps instead of being silently renumbered (the D13
// 「(1,3,7) 的线路编号保存后不压缩」 exit assertion). All failures map to the
// single machine code validation_failed, the same code v11 uses here.
package channels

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

// CodeValidationFailed is the generic 422 machine code for every rejection in
// this slice (v11 ErrorCode::ValidationFailed).
const CodeValidationFailed = sources.CodeValidationFailed

// ValidationError is a structured channels-validation failure. Every rejection
// in this slice carries the single machine code CodeValidationFailed.
type ValidationError = sources.ValidationError

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	return sources.ValidationCode(err)
}

// List-size and column-width caps, mirroring v11 LiveService constants.
const (
	// MaxURLs is MAX_URLS: the cap on live_url rows per channel.
	MaxURLs = 50
	// MaxSort is MAX_URL_SORT: live_url.sort valid explicit values are 1..255.
	MaxSort = 255
	// URLMaxRunes is URL_MAX_LENGTH: the multibyte (rune) length cap of a
	// live_url.url value (v11 mb_strlen).
	URLMaxRunes = 1024
	// QualityMaxRunes is QUALITY_MAX_LENGTH: the multibyte (rune) length cap
	// of a live_url.quality value (v11 mb_strlen).
	QualityMaxRunes = 30
)

// Protocols is the protocol whitelist for live_url.protocol
// (v11 LiveService::PROTOCOLS).
var Protocols = []string{"hls", "flv", "rtmp"}

// URLSchemes is the scheme whitelist for live_url.url
// (v11 LiveService::URL_SCHEMES), distinct from both UrlSchemeGuard's
// PLAY_URL_SCHEMES and GENERIC_URL_SCHEMES.
var URLSchemes = []string{"http", "https", "rtmp"}

// URL is one normalized channel line (live_url row). Sort is the final
// allocated (or preserved) value; the persistence layer writes it verbatim.
type URL struct {
	Sort     int
	Quality  string
	Protocol string
	URL      string
}

// NormalizeURLs validates and normalizes one raw urls field value (a JSON
// array of {sort?, quality, protocol, url} objects). Rules mirror v11
// LiveService::normalizeUrls:
//
//   - raw must be a JSON array (a PHP list); an empty JSON object is accepted
//     as an empty list because v11 decodes {} into [];
//   - at most MaxURLs entries, otherwise validation_failed;
//   - each entry must be a JSON object (a PHP associative array); the only
//     allowed keys are sort, quality, protocol and url, otherwise
//     validation_failed;
//   - quality, protocol and url are required keys; quality is a non-empty
//     guarded string of at most QualityMaxRunes runes; protocol is one of
//     Protocols (case-sensitive, no trim); url is a non-empty guarded string
//     of at most URLMaxRunes runes whose scheme is in URLSchemes;
//   - sort is optional; when present it must be a native JSON integer in
//     [1, MaxSort] and unique within the batch, otherwise validation_failed;
//   - missing sorts are allocated gap-preserving (see the shared allocator),
//     so explicit gaps such as (1,3,7) survive unchanged.
//
// The result preserves input order; it never renumbers an explicit sort.
func NormalizeURLs(raw json.RawMessage) ([]URL, error) {
	entries, err := decodeJSONArray(raw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	if len(entries) > MaxURLs {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	sortGiven := make([]int, len(entries))
	parsed := make([]URL, len(entries))

	for i, entryRaw := range entries {
		obj, err := decodeJSONObject(entryRaw)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		for k := range obj {
			if k != "sort" && k != "quality" && k != "protocol" && k != "url" {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
		}

		quality, err := guardedString(obj, "quality", QualityMaxRunes)
		if err != nil || quality == "" {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}

		protocol, err := protocolValue(obj)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}

		urlStr, err := guardedString(obj, "url", URLMaxRunes)
		if err != nil || urlStr == "" || !sources.IsAllowedScheme(urlStr, URLSchemes) {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}

		if rawSort, ok := obj["sort"]; ok {
			sort, ok := strictJSONIntInRange(rawSort, 1, MaxSort)
			if !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
			sortGiven[i] = sort
		}

		parsed[i] = URL{Quality: quality, Protocol: protocol, URL: urlStr}
	}

	sorts, err := sources.AllocateSequence(sortGiven, MaxSort)
	if err != nil {
		return nil, err
	}
	for i := range parsed {
		parsed[i].Sort = sorts[i]
	}
	return parsed, nil
}

// phpTrimChars is PHP trim()'s default character list, matching v11's
// assertGuardedString trim. It deliberately excludes Unicode whitespace and
// form feed (\f): a trailing \f is left in place and then rejected by
// hasDisallowedChar, and U+3000/zwsp ending characters are preserved.
const phpTrimChars = " \t\n\r\x00\x0B"

// guardedString mirrors v11 LiveService::assertGuardedString for the quality
// and url keys: the key must be present, its value must be a non-null string,
// trimmed with PHP's default charlist, at most maxRunes runes and free of
// format/control characters. The non-empty requirement is enforced by the
// caller (v11 checks quality/url emptiness separately from this helper).
func guardedString(obj map[string]json.RawMessage, key string, maxRunes int) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", errors.New("required string missing")
	}
	if isJSONNull(raw) {
		return "", errors.New("must be a string")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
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

// protocolValue mirrors v11's protocol check: the key must be present, its
// value must be a string and exactly one of Protocols (case-sensitive, no
// trim). Every other shape — null, number, boolean, unknown value — is invalid.
func protocolValue(obj map[string]json.RawMessage) (string, error) {
	raw, ok := obj["protocol"]
	if !ok {
		return "", errors.New("required protocol missing")
	}
	if isJSONNull(raw) {
		return "", errors.New("protocol must be a string")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	for _, p := range Protocols {
		if s == p {
			return s, nil
		}
	}
	return "", errors.New("protocol not allowed")
}

// strictJSONIntInRange mirrors v11 ConcernsStrictIntegers::strictJsonIntInRange
// (LiveService.php:365-367): only a native JSON integer — a bare ASCII digit
// sequence, i.e. a JSON number with no '.', 'e'/'E', '-', leading '+', and not
// a quoted string — within [min, max] qualifies.
func strictJSONIntInRange(raw json.RawMessage, min, max int) (int, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	switch t[0] {
	case '"', '-', '.', '+':
		// Quoted string, negative, leading-dot or leading-plus: never a PHP int.
		return 0, false
	}
	if !isDigits(string(t)) {
		return 0, false
	}
	v, err := strconv.Atoi(string(t))
	if err != nil || v < min || v > max {
		return 0, false
	}
	return v, true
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
// array_is_list([]) is true, so normalizeUrls treats such an entry as an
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
