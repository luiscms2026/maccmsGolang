package channelwrite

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

// Patch is the decoded, validated channel write payload. A nil field means
// "absent from the request"; the Service then keeps the existing value (update)
// or applies the v11 default (create). Every non-nil scalar field is already
// guarded; URLs/I18n keep the raw JSON so the Service normalizes them (the urls
// and i18n normalization need the injected dependencies).
type Patch struct {
	CateID   *uint32
	Name     *string
	Sub      *string
	En       *string
	Pic      *string
	Status   *uint8
	IsLocked *uint8
	Sort     *uint32
	Level    *uint8
	Blurb    *string
	Content  *string
	URLs     *json.RawMessage
	I18n     *json.RawMessage
}

// BatchSet is the decoded, validated batch `set` object (v11
// LiveService::normalizeBatchSet): only status/is_locked/sort/cate_id, each
// already range-checked. The cate_id existence check is a Service concern.
type BatchSet struct {
	Status   *uint8
	IsLocked *uint8
	Sort     *uint32
	CateID   *uint32
}

// BatchResult mirrors v11 LiveService::batch return. v11 counts the passed ids
// (not the actually-affected rows) and never distinguishes missing ids, so
// Updated == Matched and Skipped is always empty.
type BatchResult struct {
	Matched int
	Updated int
}

// allowedTopLevelKeys is the top-level write whitelist, mirroring v11
// LiveService::ALLOWED_TOP_LEVEL_KEYS. Any other key (id, hits, letter, ...) is
// rejected with validation_failed.
var allowedTopLevelKeys = map[string]struct{}{
	"cate_id": {}, "name": {}, "sub": {}, "en": {}, "pic": {}, "status": {},
	"is_locked": {}, "sort": {}, "level": {}, "blurb": {}, "content": {},
	"urls": {}, "i18n": {},
}

// Decode validates a raw channel write payload (a JSON object) and returns the
// present, guarded fields as a Patch. Rules mirror v11 LiveService save/persist:
//
//   - raw must be a JSON object; an empty object is a valid "all fields absent"
//     patch;
//   - only the whitelist keys are allowed;
//   - name/sub/en/pic/blurb must be strings trimmed with PHP's default charlist,
//     capped at their column widths in runes and free of format/control chars;
//   - pic, when non-empty, must carry an ImageSchemes scheme;
//   - status/is_locked/sort/level/cate_id must pass ConcernsStrictIntegers::
//     strictUint within their ranges (a native non-negative JSON integer or a
//     digit-string without a leading zero);
//   - content must be a string within ContentMaxBytes (never trimmed/format-
//     guarded — it is HTML, purified later);
//   - urls/i18n are passed through as raw JSON for the Service to normalize.
//
// The merge/defaults (name required, en slug fallback, cate_id existence, urls
// full-replace, i18n keep-if-absent) are applied by Service.save, not here.
func Decode(raw json.RawMessage) (Patch, error) {
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return Patch{}, &ValidationError{Code: CodeValidationFailed}
	}
	for k := range obj {
		if _, ok := allowedTopLevelKeys[k]; !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
	}

	var p Patch

	if r, ok := obj["cate_id"]; ok {
		v, ok := strictUint(r, MaxID)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.CateID = &v
	}
	if r, ok := obj["name"]; ok {
		v, err := guardedString(r, NameMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Name = &v
	}
	if r, ok := obj["sub"]; ok {
		v, err := guardedString(r, SubMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Sub = &v
	}
	if r, ok := obj["en"]; ok {
		v, err := guardedString(r, EnMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.En = &v
	}
	if r, ok := obj["pic"]; ok {
		v, err := guardedString(r, PicMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		if v != "" && !sources.IsAllowedScheme(v, ImageSchemes) {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Pic = &v
	}
	if r, ok := obj["status"]; ok {
		v, ok := strictUint(r, 1)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		st := uint8(v)
		p.Status = &st
	}
	if r, ok := obj["is_locked"]; ok {
		v, ok := strictUint(r, 1)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		lv := uint8(v)
		p.IsLocked = &lv
	}
	if r, ok := obj["sort"]; ok {
		v, ok := strictUint(r, SortMax)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Sort = &v
	}
	if r, ok := obj["level"]; ok {
		v, ok := strictUint(r, LevelMax)
		if !ok {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		lv := uint8(v)
		p.Level = &lv
	}
	if r, ok := obj["blurb"]; ok {
		v, err := guardedString(r, BlurbMaxLength)
		if err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Blurb = &v
	}
	if r, ok := obj["content"]; ok {
		if isJSONNull(r) {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		var s string
		if err := json.Unmarshal(r, &s); err != nil {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		if len(s) > ContentMaxBytes {
			return Patch{}, &ValidationError{Code: CodeValidationFailed}
		}
		p.Content = &s
	}
	if r, ok := obj["urls"]; ok {
		p.URLs = &r
	}
	if r, ok := obj["i18n"]; ok {
		p.I18n = &r
	}

	return p, nil
}

// allowedBatchKeys is the batch payload whitelist (v11
// LiveService::ALLOWED_BATCH_KEYS).
var allowedBatchKeys = map[string]struct{}{
	"ids": {}, "set": {},
}

// DecodeBatch validates a raw batch payload (a JSON object `{ids, set}`) and
// returns the validated ids and set. Rules mirror v11 LiveService::batch /
// normalizeBatchIds / normalizeBatchSet:
//
//   - only ids/set keys are allowed, both required;
//   - ids must be a non-empty JSON list of at most MaxBatchIDs strict positive
//     integers (≤ MaxID);
//   - set must be a non-empty JSON object whose keys ⊆ {status,is_locked,sort,
//     cate_id}; status/is_locked/sort are strictUint within their ranges; cate_id
//     is a strict positive integer (its existence is checked by Service.Batch).
func DecodeBatch(raw json.RawMessage) ([]uint32, BatchSet, error) {
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return nil, BatchSet{}, &ValidationError{Code: CodeValidationFailed}
	}
	for k := range obj {
		if _, ok := allowedBatchKeys[k]; !ok {
			return nil, BatchSet{}, &ValidationError{Code: CodeValidationFailed}
		}
	}

	idsRaw, ok := obj["ids"]
	if !ok {
		return nil, BatchSet{}, &ValidationError{Code: CodeValidationFailed}
	}
	ids, err := normalizeBatchIDs(idsRaw)
	if err != nil {
		return nil, BatchSet{}, &ValidationError{Code: CodeValidationFailed}
	}

	setRaw, ok := obj["set"]
	if !ok {
		return nil, BatchSet{}, &ValidationError{Code: CodeValidationFailed}
	}
	set, err := normalizeBatchSet(setRaw)
	if err != nil {
		return nil, BatchSet{}, &ValidationError{Code: CodeValidationFailed}
	}

	return ids, set, nil
}

func normalizeBatchIDs(raw json.RawMessage) ([]uint32, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, errors.New("ids must be a list")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(t, &items); err != nil {
		return nil, err
	}
	if len(items) == 0 || len(items) > MaxBatchIDs {
		return nil, errors.New("ids out of range")
	}
	ids := make([]uint32, len(items))
	for i, item := range items {
		v, ok := strictPosInt(item)
		if !ok {
			return nil, errors.New("invalid id")
		}
		ids[i] = v
	}
	return ids, nil
}

func normalizeBatchSet(raw json.RawMessage) (BatchSet, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return BatchSet{}, errors.New("set must be an object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return BatchSet{}, err
	}
	if len(m) == 0 {
		// v11: {} decodes to PHP [] and array_is_list([]) is true → rejected.
		return BatchSet{}, errors.New("set must not be empty")
	}
	for k := range m {
		if k != "status" && k != "is_locked" && k != "sort" && k != "cate_id" {
			return BatchSet{}, errors.New("unknown set key")
		}
	}

	var set BatchSet
	if r, ok := m["status"]; ok {
		v, ok := strictUint(r, 1)
		if !ok {
			return BatchSet{}, errors.New("invalid status")
		}
		st := uint8(v)
		set.Status = &st
	}
	if r, ok := m["is_locked"]; ok {
		v, ok := strictUint(r, 1)
		if !ok {
			return BatchSet{}, errors.New("invalid is_locked")
		}
		lv := uint8(v)
		set.IsLocked = &lv
	}
	if r, ok := m["sort"]; ok {
		v, ok := strictUint(r, SortMax)
		if !ok {
			return BatchSet{}, errors.New("invalid sort")
		}
		set.Sort = &v
	}
	if r, ok := m["cate_id"]; ok {
		v, ok := strictPosInt(r)
		if !ok {
			return BatchSet{}, errors.New("invalid cate_id")
		}
		set.CateID = &v
	}
	return set, nil
}

// phpTrimChars is PHP trim()'s default character list, matching v11's
// assertGuardedString trim. It deliberately excludes Unicode whitespace and
// form feed (\f): a trailing \f is left in place and then rejected by
// hasDisallowedChar, and U+3000/zwsp ending characters are preserved.
const phpTrimChars = " \t\n\r\x00\x0B"

// guardedString mirrors v11 assertGuardedString: the raw value must be a
// non-null JSON string, trimmed with PHP's default charlist, at most maxRunes
// runes (mb_strlen) and free of format/control characters. It returns the
// trimmed value; any non-blank requirement is enforced by the caller.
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

// strictPosInt mirrors v11 ConcernsStrictIntegers::strictPosInt: strictUint and
// strictly greater than 0.
func strictPosInt(raw json.RawMessage) (uint32, bool) {
	v, ok := strictUint(raw, MaxID)
	if !ok {
		return 0, false
	}
	return v, v > 0
}

// digitsUint validates a digit-only string form (v11 strictUint's string
// branch): non-empty, every byte ASCII '0'-'9', no leading zero unless the whole
// value is "0", and within [0, max].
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
