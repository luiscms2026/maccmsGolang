// Package relations implements the D03 content_relation normalization slice:
// the two target forms — free name (dst_name, v10 legacy) and ID (dst_id,
// real-row reference) — their validation and the silent de-duplication rules.
//
// content_relation links one content row (src_mid/src_id) to targets in the
// same or other modules (vod/art/manga). A target is expressed in exactly one
// of two forms, mirroring v11 ContentRelationService::normalize():
//
//   - ID form {dst_mid, dst_id}: dst_id must be a positive id that hits the
//     dst_mid table. Row existence is verified via the injected Exists hook;
//     a nil hook skips that verification (the DB-backed check belongs to the
//     integration layer).
//   - Name form {dst_mid, dst_name}: a free-text name carried over from v10
//     comma-string migrations (stored as dst_id=0). It is trimmed, at most
//     255 UTF-8 runes and must not contain a comma.
//
// De-duplication is silent and form-aware. The two forms live in separate key
// namespaces ("id:" vs "name:"), so an ID item and a name item never collapse
// into each other even when they share dst_mid. Within a form, duplicates are
// keyed by (dst_mid, dst_id) for the ID form and by (dst_mid, trimmed name)
// for the name form; the first occurrence keeps its position, which becomes
// the `sort` order on write. Normalize and Decode are pure and deterministic
// except the injected Exists hook; they touch no persistence, network or
// database.
//
// Name trimming mirrors PHP trim()'s default " \t\n\r\0\x0B" charlist
// (v11 ContentRelationService::normalize), not all Unicode whitespace: a name
// padded with U+3000 or U+00A0 keeps those runes and stays non-empty even when
// it consists only of them.
//
// Decode is the strict JSON boundary for the same normalize(): it turns the raw
// request array into the typed []Input that Normalize consumes, rejecting
// unknown keys, non-object items, non-native dst_mid and non-strict dst_id at
// the wire edge. Every rejection maps to v11's validation_failed 422.
//
// Normalization and decoding are pure and deterministic except the injected
// Exists hook. The write-back slice (Replace) lives in replace.go and expresses
// persistence through the Store interface.
package relations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Mid identifies a content module carried by content_relation.dst_mid.
type Mid int8

// Target modules referenced by content_relation (v11 ContentRelationService::TABLES).
const (
	MidVod   Mid = 1
	MidArt   Mid = 2
	MidManga Mid = 12
)

// MaxRelations is the per-source upper bound on relation items (v11
// ContentRelationService::MAX_RELATIONS).
const MaxRelations = 500

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// Item is a normalized, de-duplicated relation target in first-occurrence
// input order. Exactly one form is active:
//
//   - ID form:   DstID > 0 and DstName == "".
//   - Name form: DstID == 0 and DstName != "".
//
// DstID is uint32 to match the unsigned 32-bit dst_id column; a value larger
// than math.MaxUint32 cannot appear at this boundary.
type Item struct {
	DstMid  Mid
	DstID   uint32
	DstName string
}

// Input is one raw relation element as decoded from JSON. Exactly one of
// DstID or DstName must be set; setting both or neither is rejected. This
// pointer shape preserves v11's wire distinction between the {dst_mid, dst_id}
// and {dst_mid, dst_name} objects.
type Input struct {
	DstMid  Mid
	DstID   *uint32
	DstName *string
}

// Exists reports whether dstMid has a row with the given dstID. A nil hook
// skips the row-existence check; callers that own the storage step (or pure
// unit tests) pass nil, while the DB-backed integration layer supplies the
// real lookup.
type Exists func(ctx context.Context, dstMid Mid, dstID uint32) (bool, error)

// Sentinel errors. Detail (mid/id) is wrapped with %w so callers can use
// errors.Is. The HTTP adapter maps these to 422 validation failures.
var (
	// ErrTooMany reports more than MaxRelations items.
	ErrTooMany = errors.New("relations: too many items")
	// ErrForm reports an item carrying both or neither of dst_id/dst_name.
	ErrForm = errors.New("relations: item must carry exactly one of dst_id or dst_name")
	// ErrDstMid reports a dst_mid outside the allowed set.
	ErrDstMid = errors.New("relations: dst_mid not allowed")
	// ErrDstID reports a non-positive dst_id.
	ErrDstID = errors.New("relations: dst_id must be positive")
	// ErrDstIDMissing reports an ID-form target whose row does not exist.
	ErrDstIDMissing = errors.New("relations: dst_id not found")
	// ErrDstName reports an invalid dst_name (empty after trim, over 255
	// runes, or containing a comma).
	ErrDstName = errors.New("relations: dst_name invalid")

	// Wire-level strict-decode sentinels. Each maps to v11's validation_failed
	// 422 at the HTTP boundary; distinct errors keep each rule cheap to assert.

	// ErrNotList reports the payload is not a JSON array of relation items.
	ErrNotList = errors.New("relations: payload must be a JSON array")
	// ErrNotObject reports a relation item that is not a JSON object.
	ErrNotObject = errors.New("relations: item must be a JSON object")
	// ErrUnknownKey reports an item whose keys are not exactly {dst_mid,dst_id}
	// or {dst_mid,dst_name}: an extra/unknown key, a missing dst_mid, or both/
	// neither of dst_id and dst_name.
	ErrUnknownKey = errors.New("relations: item keys must be exactly dst_mid+dst_id or dst_mid+dst_name")
	// ErrDstMidInt reports a dst_mid that is not a native JSON integer fitting
	// an int8 (a JSON string "1" is rejected, as is a float).
	ErrDstMidInt = errors.New("relations: dst_mid must be a native JSON integer")
	// ErrDstIDInt reports a dst_id that is not a strict positive integer at most
	// 2^32-1 (mirrors v11 strictPosInt plus the uint32 column cap).
	ErrDstIDInt = errors.New("relations: dst_id must be a strict positive integer")
	// ErrDstNameType reports a dst_name that is not a JSON string.
	ErrDstNameType = errors.New("relations: dst_name must be a JSON string")
)

// Normalize validates and silently de-duplicates raw relation targets,
// returning them in first-occurrence input order. allowedMids restricts the
// accepted dst_mid values. When exists is non-nil, ID-form targets whose
// dst_id is not found in the dst_mid table are rejected with ErrDstIDMissing;
// a nil exists skips that lookup. A nil or empty raw list normalizes to an
// empty (non-nil) slice.
func Normalize(ctx context.Context, raw []Input, allowedMids []Mid, exists Exists) ([]Item, error) {
	if len(raw) > MaxRelations {
		return nil, ErrTooMany
	}

	allowed := make(map[Mid]struct{}, len(allowedMids))
	for _, m := range allowedMids {
		allowed[m] = struct{}{}
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]Item, 0, len(raw))
	for _, in := range raw {
		isID, ok := form(in)
		if !ok {
			return nil, ErrForm
		}
		if _, ok := allowed[in.DstMid]; !ok {
			return nil, fmt.Errorf("%w: %d", ErrDstMid, in.DstMid)
		}

		var item Item
		var key string
		if isID {
			id := *in.DstID
			if id == 0 {
				return nil, ErrDstID
			}
			if exists != nil {
				found, err := exists(ctx, in.DstMid, id)
				if err != nil {
					return nil, err
				}
				if !found {
					return nil, fmt.Errorf("%w: mid=%d id=%d", ErrDstIDMissing, in.DstMid, id)
				}
			}
			item = Item{DstMid: in.DstMid, DstID: id}
			key = fmt.Sprintf("%d:id:%d", in.DstMid, id)
		} else {
			name := strings.Trim(*in.DstName, phpTrimChars)
			if name == "" || utf8.RuneCountInString(name) > 255 || strings.Contains(name, ",") {
				return nil, ErrDstName
			}
			item = Item{DstMid: in.DstMid, DstName: name}
			key = fmt.Sprintf("%d:name:%s", in.DstMid, name)
		}

		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out, nil
}

// form reports which of the two target forms an input item carries. ok is
// false when both DstID and DstName are set or neither is set.
func form(in Input) (isID, ok bool) {
	hasID := in.DstID != nil
	hasName := in.DstName != nil
	if hasID == hasName {
		return false, false
	}
	return hasID, true
}

// Decode strictly decodes the raw JSON array of relation items into typed Input
// values, mirroring the wire-level rules of v11
// ContentRelationService::normalize():
//
//   - the payload must be a JSON array of at most MaxRelations items;
//   - each item must be a JSON object whose keys are exactly {dst_mid, dst_id}
//     or {dst_mid, dst_name} — any other key, or an item carrying both/neither
//     of dst_id/dst_name, is rejected with ErrUnknownKey;
//   - dst_mid must be a native JSON integer (a JSON string such as "1" is
//     rejected) that fits in an int8;
//   - dst_id must be a strict positive integer — a JSON integer or a pure-digit
//     string without a leading zero (except "0" itself), positive and at most
//     2^32-1 — mirroring v11 ConcernsStrictIntegers::strictPosInt plus the
//     uint32 column cap;
//   - dst_name must be a JSON string.
//
// Decode owns only the JSON shape and type rules; semantic validation (allowed
// dst_mid set, row existence, name trimming/length/comma, de-duplication) is
// Normalize's job. The result feeds directly into Normalize:
//
//	items, err := Decode(raw)
//	…
//	norm, err := Normalize(ctx, items, allowedMids, exists)
func Decode(raw json.RawMessage) ([]Input, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, ErrNotList
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(t, &entries); err != nil {
		return nil, ErrNotList
	}
	if len(entries) > MaxRelations {
		return nil, ErrTooMany
	}

	out := make([]Input, 0, len(entries))
	for _, entry := range entries {
		obj, err := decodeObject(entry)
		if err != nil {
			return nil, ErrNotObject
		}
		in, err := decodeItem(obj)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, nil
}

// decodeObject decodes raw as a JSON object, rejecting arrays, null and
// scalars (v11's is_array + !array_is_list per-item check).
func decodeObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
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

// decodeItem validates one item object's key set and field types, producing the
// typed Input. The key-set rule mirrors v11's sorted-keys comparison: exactly
// {dst_id, dst_mid} or {dst_mid, dst_name}.
func decodeItem(obj map[string]json.RawMessage) (Input, error) {
	_, hasMid := obj["dst_mid"]
	_, hasID := obj["dst_id"]
	_, hasName := obj["dst_name"]

	if !hasMid || hasID == hasName || len(obj) != 2 {
		return Input{}, ErrUnknownKey
	}

	mid, ok := strictNativeInt8(obj["dst_mid"])
	if !ok {
		return Input{}, ErrDstMidInt
	}

	if hasID {
		id, ok := strictPosUint32(obj["dst_id"])
		if !ok {
			return Input{}, ErrDstIDInt
		}
		return Input{DstMid: mid, DstID: &id}, nil
	}

	if bytes.Equal(bytes.TrimSpace(obj["dst_name"]), []byte("null")) {
		return Input{}, ErrDstNameType
	}
	var name string
	if err := json.Unmarshal(obj["dst_name"], &name); err != nil {
		return Input{}, ErrDstNameType
	}
	return Input{DstMid: mid, DstName: &name}, nil
}

// strictNativeInt8 mirrors v11's is_int() requirement for dst_mid: only a
// native JSON integer (a bare digit sequence with no '.', 'e'/'E', '-', '+' and
// not a quoted string) that fits in an int8 qualifies.
func strictNativeInt8(raw json.RawMessage) (Mid, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	switch t[0] {
	case '"', '-', '.', '+':
		return 0, false
	}
	if !isDigits(string(t)) {
		return 0, false
	}
	v, err := strconv.ParseInt(string(t), 10, 8)
	if err != nil {
		return 0, false
	}
	return Mid(v), true
}

// strictPosUint32 mirrors v11 ConcernsStrictIntegers::strictPosInt plus the
// content_relation.dst_id uint32 column cap: only a JSON integer (no
// fraction/exponent/negative) or a pure-digit string without a leading zero
// (except "0" itself) that is strictly positive and at most 2^32-1 qualifies.
func strictPosUint32(raw json.RawMessage) (uint32, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}

	switch t[0] {
	case '"':
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return 0, false
		}
		if s == "" || !isDigits(s) || (len(s) > 1 && s[0] == '0') {
			return 0, false
		}
		v, err := strconv.ParseUint(s, 10, 32)
		if err != nil || v == 0 {
			return 0, false
		}
		return uint32(v), true
	case '-', '.', 'e', 'E':
		return 0, false
	default:
		if !isDigits(string(t)) {
			return 0, false
		}
		v, err := strconv.ParseUint(string(t), 10, 32)
		if err != nil || v == 0 {
			return 0, false
		}
		return uint32(v), true
	}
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
