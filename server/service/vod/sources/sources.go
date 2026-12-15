// Package sources implements the D02 「影片播放/下载线路与集号」 validation
// slice for the play_sources / down_sources fields of the vod write path
// (v11 VodService::normalizeSourceList,
// app/common/service/VodService.php:796).
//
// It owns exactly the rules named in the task — input validation, the
// gap-preserving sid/nid allocation (SequenceNumberAllocator), canonical
// sid/nid ordering, and the URL scheme / format-char guards — and nothing else.
// It is a pure, self-contained slice with no database, cache or network: it
// turns a raw JSON field value into a validated, normalized []Source the
// persistence layer writes verbatim (v11 writeSources), and it does not touch
// storage.
//
// sid/nid are optional per entry; when present they must be native JSON
// integers (a JSON number with no fraction/exponent — the JSON string "1" is
// rejected), within [1, MaxSID]/[1, MaxNID], and unique within the batch.
// Missing values are filled by AllocateSequence so that a batch with gaps keeps
// its gaps instead of being silently renumbered (the 2F fix for migrated
// films). All failures map to the single machine code validation_failed, the
// same code v11 uses here.
package sources

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CodeValidationFailed is the generic 422 machine code for every rejection in
// this slice (v11 ErrorCode::ValidationFailed).
const CodeValidationFailed = "validation_failed"

// Column-width caps and list-size caps, mirroring v11 VodService constants.
const (
	// MaxSourcesPerList is MAX_PLAY_SOURCES (the same cap applies to
	// down_sources).
	MaxSourcesPerList = 255
	// MaxURLsPerSource is MAX_URLS_PER_SOURCE.
	MaxURLsPerSource = 5000
	// MaxTotalURLs is MAX_TOTAL_URLS, enforced across play+down combined by the
	// save owner, not per list.
	MaxTotalURLs = 20000
	// MaxSID is the tinyint-unsigned column width of vod_play_source.sid /
	// vod_down_source.sid.
	MaxSID = 255
	// MaxNID is the smallint-unsigned column width of vod_play_url.nid /
	// vod_down_url.nid.
	MaxNID = 65535
)

// PlayURLSchemes is the scheme whitelist for play_sources URLs
// (v11 UrlSchemeGuard::PLAY_URL_SCHEMES).
var PlayURLSchemes = []string{"http", "https", "rtmp", "rtmps", "rtsp"}

// DownURLSchemes is the scheme whitelist for down_sources URLs
// (v11 UrlSchemeGuard::DOWN_URL_SCHEMES).
var DownURLSchemes = []string{"http", "https", "ftp", "magnet", "ed2k", "thunder"}

// sourceKeys are the only allowed keys on a play/download source entry
// (v11 normalizeSourceList).
var sourceKeys = map[string]struct{}{
	"sid": {}, "flag": {}, "server": {}, "note": {}, "urls": {},
}

// urlKeys are the only allowed keys on a source URL entry.
var urlKeys = map[string]struct{}{
	"nid": {}, "name": {}, "url": {},
}

// Source is one normalized play/download line. SID and every URL.NID are final
// allocated values; the persistence layer writes them verbatim.
type Source struct {
	SID    int
	Flag   string
	Server string
	Note   string
	URLs   []URL
}

// URL is one normalized episode/address inside a source line.
type URL struct {
	NID  int
	Name string
	URL  string
}

// ValidationError is a structured sources-validation failure. Code is always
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

// NormalizeSourceList validates and normalizes one raw play_sources or
// down_sources field value (a JSON array of source objects). allowedSchemes is
// the scheme whitelist to enforce on each episode URL (PlayURLSchemes or
// DownURLSchemes).
//
// The result preserves the input order of sources and their URLs; use Sort to
// obtain the canonical sid/nid-ascending read order.
func NormalizeSourceList(raw json.RawMessage, allowedSchemes []string) ([]Source, error) {
	entries, err := decodeJSONArray(raw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	if len(entries) > MaxSourcesPerList {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	sidGiven := make([]int, len(entries))
	parsed := make([]Source, len(entries))

	for i, entryRaw := range entries {
		obj, err := decodeJSONObject(entryRaw)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		for k := range obj {
			if _, ok := sourceKeys[k]; !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
		}

		flag, err := requiredCode(obj, "flag")
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		server, err := optionalCode(obj, "server")
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		note, err := guardedString(obj, "note", 255, false)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}

		if rawSid, ok := obj["sid"]; ok {
			sid, ok := strictJSONIntInRange(rawSid, 1, MaxSID)
			if !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
			sidGiven[i] = sid
		}

		urlsRaw, ok := obj["urls"]
		if !ok {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		urls, err := normalizeURLs(urlsRaw, allowedSchemes)
		if err != nil {
			return nil, err
		}

		parsed[i] = Source{Flag: flag, Server: server, Note: note, URLs: urls}
	}

	sids, err := AllocateSequence(sidGiven, MaxSID)
	if err != nil {
		return nil, err
	}
	for i := range parsed {
		parsed[i].SID = sids[i]
	}
	return parsed, nil
}

// Sort reorders src into the canonical read shape v11 loadSources produces via
// ORDER BY sid ASC, nid ASC: sources ascending by SID, and each source's URLs
// ascending by NID. It mutates src in place and is stable for equal keys.
func Sort(src []Source) {
	sort.SliceStable(src, func(i, j int) bool { return src[i].SID < src[j].SID })
	for i := range src {
		sort.SliceStable(src[i].URLs, func(a, b int) bool { return src[i].URLs[a].NID < src[i].URLs[b].NID })
	}
}

// TotalURLs returns the total episode count across the given source lists. The
// save owner sums play and download lists and enforces MaxTotalURLs before
// persisting (v11 VodService::persist).
func TotalURLs(lists ...[]Source) int {
	n := 0
	for _, l := range lists {
		for _, s := range l {
			n += len(s.URLs)
		}
	}
	return n
}

// normalizeURLs validates and normalizes the urls array of one source entry.
func normalizeURLs(raw json.RawMessage, allowedSchemes []string) ([]URL, error) {
	entries, err := decodeJSONArray(raw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	if len(entries) > MaxURLsPerSource {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	nidGiven := make([]int, len(entries))
	urls := make([]URL, len(entries))

	for j, entryRaw := range entries {
		obj, err := decodeJSONObject(entryRaw)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		for k := range obj {
			if _, ok := urlKeys[k]; !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
		}

		urlStr, err := requiredGuardedString(obj, "url", 1024)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		if !IsAllowedScheme(urlStr, allowedSchemes) {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		name, err := guardedString(obj, "name", 100, false)
		if err != nil {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}

		if rawNid, ok := obj["nid"]; ok {
			nid, ok := strictJSONIntInRange(rawNid, 1, MaxNID)
			if !ok {
				return nil, &ValidationError{Code: CodeValidationFailed}
			}
			nidGiven[j] = nid
		}

		urls[j] = URL{Name: name, URL: urlStr}
	}

	nids, err := AllocateSequence(nidGiven, MaxNID)
	if err != nil {
		return nil, err
	}
	for j := range urls {
		urls[j].NID = nids[j]
	}
	return urls, nil
}

// decodeJSONArray decodes raw as a JSON array. Unlike a bare json.Unmarshal
// into []json.RawMessage, it rejects null (which would otherwise decode to an
// empty slice) and any non-array shape.
func decodeJSONArray(raw json.RawMessage) ([]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, errors.New("not a JSON array")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(t, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// decodeJSONObject decodes raw as a JSON object, rejecting arrays and null.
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

// strictJSONIntInRange mirrors v11 strictJsonIntInRange: only a native JSON
// integer (a bare digit sequence — a JSON number with no '.', 'e'/'E', '-',
// leading '+', and not a quoted string) within [min, max] qualifies. This is
// stricter than the batch ids rule: the JSON string "1" is rejected here.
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

// requiredCode normalizes a required flag-style code (v11 normalizePlayCode
// with required=true): the key must be present, non-null and a non-empty string.
func requiredCode(obj map[string]json.RawMessage, key string) (string, error) {
	raw, ok := obj[key]
	if !ok || isJSONNull(raw) {
		return "", errors.New("required code missing")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	return normalizePlayCode(s, true)
}

// optionalCode normalizes an optional flag-style code (server): absent means
// "", present must be a non-null string (empty string is allowed).
func optionalCode(obj map[string]json.RawMessage, key string) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", nil
	}
	if isJSONNull(raw) {
		return "", errors.New("code must be a string")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	return normalizePlayCode(s, false)
}

// guardedString normalizes an optional single-line string (note, name): absent
// means ""; present must be a non-null string within maxRunes runes and free of
// disallowed format/control characters.
func guardedString(obj map[string]json.RawMessage, key string, maxRunes int, required bool) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", nil
	}
	if isJSONNull(raw) {
		return "", errors.New("must be a string")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	return assertGuardedString(s, maxRunes, required)
}

// requiredGuardedString normalizes a required single-line string (url): the key
// must be present, non-null and non-empty after trimming.
func requiredGuardedString(obj map[string]json.RawMessage, key string, maxRunes int) (string, error) {
	raw, ok := obj[key]
	if !ok || isJSONNull(raw) {
		return "", errors.New("required string missing")
	}
	s, err := jsonString(raw)
	if err != nil {
		return "", err
	}
	return assertGuardedString(s, maxRunes, true)
}

func jsonString(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("must be a string")
	}
	return s, nil
}

// normalizePlayCode mirrors v11 normalizePlayCode: trim, reject empty when
// required, append "_" to pure-digit codes, then require ^[A-Za-z0-9_-]{1,30}$.
// It does not check that the code exists in the player/play_server dictionaries
// (v11 intentionally allows unknown codes from采集).
func normalizePlayCode(s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", errors.New("code required")
		}
		return "", nil
	}
	if isDigits(s) {
		s += "_"
	}
	if !playCodeRe.MatchString(s) {
		return "", errors.New("code format invalid")
	}
	return s, nil
}

// assertGuardedString mirrors v11 assertGuardedString: trim, optional non-empty
// requirement, multibyte rune length cap and the format/control-char guard.
func assertGuardedString(s string, maxRunes int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if required && s == "" {
		return "", errors.New("required string empty")
	}
	if utf8.RuneCountInString(s) > maxRunes {
		return "", errors.New("string too long")
	}
	if hasDisallowedChar(s) {
		return "", errors.New("disallowed character")
	}
	return s, nil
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
