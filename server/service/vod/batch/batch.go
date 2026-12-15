// Package batch implements the D02 「影片批量操作」 request-validation slice
// for POST /admin/vods/batch (v11 Vod.php:151 → VodService::batch →
// VodService::parseBatchRequest, app/common/service/VodService.php:1893).
//
// It covers exactly the two rules named in the task — target mutual exclusion
// (ids XOR filter) and action validation (at least one action; recycle/restore/
// delete exclusivity; the delete+ids cap; strict ids) — plus the unknown-key
// guard that shares the same envelope. It is a pure, self-contained slice with
// no database, cache or network: it produces a validated, normalized request
// shape the executor consumes, and does not apply any operation to rows.
//
// The machine codes below match v11 ErrorCode strings
// (app/common/enum/ErrorCode.php:62–65) so the HTTP adapter maps them 1:1 to
// 422 responses. Contents of the non-exclusive actions (`set`, `replace`,
// `remove_play_flag`, `remove_down_flag`, `rename_play_flag`) and the filter
// value are normalized by later slices; this package records only their
// presence, which is all the action-conflict rule needs.
package batch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

// Machine codes carried by ValidationError. They match v11 ErrorCode strings.
const (
	// CodeValidationFailed is the generic 422 for unknown keys, malformed ids
	// or a non-true op flag (v11 ErrorCode::ValidationFailed).
	CodeValidationFailed = "validation_failed"
	// CodeTargetInvalid is returned when neither or both of ids/filter are
	// present (v11 ErrorCode::VodBatchTargetInvalid).
	CodeTargetInvalid = "vod_batch_target_invalid"
	// CodeOpRequired is returned when no action key is present
	// (v11 ErrorCode::VodBatchOpRequired).
	CodeOpRequired = "vod_batch_op_required"
	// CodeOpConflict is returned when recycle/restore/delete are combined with
	// each other or with any other action (v11 ErrorCode::VodBatchOpConflict).
	CodeOpConflict = "vod_batch_op_conflict"
	// CodeTooMany is returned when delete+ids targets more than maxDelete rows
	// (v11 ErrorCode::VodBatchTooMany).
	CodeTooMany = "vod_batch_too_many"
)

const (
	// maxIDs is the generic ids-mode cap (v11 normalizeBatchIds hardcodes 1000
	// for every operation): a non-empty list of at most 1000 strict positive
	// ints. Exceeding it is a validation_failed.
	maxIDs = 1000
	// maxDelete is v11 BATCH_MAX_DELETE: an ids-mode delete targets at most 1000
	// rows. Note maxDelete == maxIDs in v11, so this guard is unreachable through
	// the public path — normalizeBatchIDs rejects more than maxIDs rows first
	// with validation_failed. It is kept for parity and tested directly.
	maxDelete = 1000
	// maxID is the uint32 column width of vod.id (4294967295), the upper bound
	// accepted by v11 normalizeBatchIds.
	maxID = 1<<32 - 1
)

// allowedKeys mirrors v11 ALLOWED_BATCH_KEYS. Presence of any other key is a
// validation_failed.
var allowedKeys = map[string]struct{}{
	"ids": {}, "filter": {}, "set": {}, "remove_play_flag": {}, "remove_down_flag": {},
	"rename_play_flag": {}, "replace": {}, "recycle": {}, "restore": {}, "delete": {},
}

// opKeys are the action keys: every allowed key except the two target keys.
// Order is significant for error output only; presence is what matters.
var opKeys = []string{
	"set", "remove_play_flag", "remove_down_flag", "rename_play_flag", "replace",
	"recycle", "restore", "delete",
}

// exclusiveOps are recycle/restore/delete: mutually exclusive with each other
// and with every other action (v11 parseBatchRequest exclusive set).
var exclusiveOps = map[string]struct{}{
	"recycle": {}, "restore": {}, "delete": {},
}

// fieldNameRe mirrors v11 RequestKeyName::forField (issue #1719): only an
// identifier-shaped key ([A-Za-z0-9_]{1,64}) is reflected back in the failure
// envelope `field`; anything else is omitted to avoid reflecting raw input.
var fieldNameRe = regexp.MustCompile(`\A[A-Za-z0-9_]{1,64}\z`)

// Request is the raw batch request body decoded as a JSON object. Keys hold
// the raw JSON values so presence (key exists) stays distinguishable from
// null, and number-vs-string stays distinguishable for the strict integer
// rules.
type Request map[string]json.RawMessage

// Parsed is the validated, normalized batch request. Exactly one of IDs /
// Filter is populated (ids XOR filter). The three exclusive actions are
// normalized to booleans; the remaining actions carry only their presence.
type Parsed struct {
	// IDs is the deduplicated, ascending id list in ids mode; nil in filter mode.
	IDs []uint64
	// Filter is the raw JSON filter object in filter mode; nil in ids mode.
	Filter json.RawMessage

	// Recycle/Restore/Delete are the validated exclusive actions. When true the
	// corresponding key was present and held exactly JSON true (v11 boolOpFlag).
	Recycle bool
	Restore bool
	Delete  bool

	// Presence of the remaining, non-exclusive actions. Their contents are
	// normalized by later slices; here only presence is recorded.
	HasSet            bool
	HasRemovePlayFlag bool
	HasRemoveDownFlag bool
	HasRenamePlayFlag bool
	HasReplace        bool
}

// ValidationError is a structured batch-validation failure. Code is one of the
// Code* constants; Field is the offending request key for the unknown-key case
// (v11 issue #1719), empty otherwise.
type ValidationError struct {
	Code  string
	Field string
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Field)
	}
	return e.Code
}

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Code
	}
	return ""
}

// Validate enforces the batch request rules in v11 parseBatchRequest order and
// returns the normalized request. It never touches storage: the executor slice
// applies the returned Parsed.
func Validate(req Request) (*Parsed, error) {
	// 1. Unknown keys (v11 assertNoUnknownKeys).
	for k := range req {
		if _, ok := allowedKeys[k]; !ok {
			return nil, &ValidationError{Code: CodeValidationFailed, Field: fieldName(k)}
		}
	}

	// 2. Target mutual exclusion: exactly one of ids / filter (v11 `===` on the
	// two presence booleans — both absent or both present are invalid).
	_, hasIDs := req["ids"]
	_, hasFilter := req["filter"]
	if hasIDs == hasFilter {
		return nil, &ValidationError{Code: CodeTargetInvalid}
	}

	// 3. At least one action (v11 ops empty check).
	ops := presentOps(req)
	if len(ops) == 0 {
		return nil, &ValidationError{Code: CodeOpRequired}
	}

	// 4. Action exclusivity: recycle/restore/delete are exclusive with each
	// other and with every other action (v11 exclusive set rule).
	exclusive := 0
	for _, k := range ops {
		if _, ok := exclusiveOps[k]; ok {
			exclusive++
		}
	}
	if exclusive > 1 || (exclusive == 1 && len(ops) > 1) {
		return nil, &ValidationError{Code: CodeOpConflict}
	}

	// 5. Normalize the exclusive flags (v11 boolOpFlag: present ⇒ must be true).
	p := &Parsed{}
	var err error
	if p.Recycle, err = boolOpFlag(req, "recycle"); err != nil {
		return nil, err
	}
	if p.Restore, err = boolOpFlag(req, "restore"); err != nil {
		return nil, err
	}
	if p.Delete, err = boolOpFlag(req, "delete"); err != nil {
		return nil, err
	}
	p.HasSet = hasKey(req, "set")
	p.HasRemovePlayFlag = hasKey(req, "remove_play_flag")
	p.HasRemoveDownFlag = hasKey(req, "remove_down_flag")
	p.HasRenamePlayFlag = hasKey(req, "rename_play_flag")
	p.HasReplace = hasKey(req, "replace")

	// 6. Target payload.
	if hasFilter {
		raw := req["filter"]
		if !validFilter(raw) {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		p.Filter = raw
		return p, nil
	}

	ids, err := normalizeBatchIDs(req["ids"])
	if err != nil {
		return nil, err
	}
	if err := validateDeleteCap(p.Delete, ids); err != nil {
		return nil, err
	}
	p.IDs = ids
	return p, nil
}

// validateDeleteCap enforces v11 BATCH_MAX_DELETE on ids-mode delete. Through
// Validate this branch is unreachable (normalizeBatchIDs caps at the equal
// maxIDs first), but it is kept as a named step so the vod_batch_too_many code
// path is covered by a direct test and available if the two caps ever diverge.
func validateDeleteCap(isDelete bool, ids []uint64) error {
	if isDelete && len(ids) > maxDelete {
		return &ValidationError{Code: CodeTooMany}
	}
	return nil
}

// presentOps returns the action keys present in the request, in opKeys order.
func presentOps(req Request) []string {
	var ops []string
	for _, k := range opKeys {
		if hasKey(req, k) {
			ops = append(ops, k)
		}
	}
	return ops
}

func hasKey(req Request, key string) bool {
	_, ok := req[key]
	return ok
}

// boolOpFlag mirrors v11 boolOpFlag: absent ⇒ false; present ⇒ the value must
// be exactly JSON true, else validation_failed.
func boolOpFlag(req Request, key string) (bool, error) {
	raw, ok := req[key]
	if !ok {
		return false, nil
	}
	if !bytes.Equal(bytes.TrimSpace(raw), []byte("true")) {
		return false, &ValidationError{Code: CodeValidationFailed}
	}
	return true, nil
}

// normalizeBatchIDs mirrors v11 normalizeBatchIds: a non-empty JSON list of at
// most maxIDs strict positive ints (≤ maxID), deduplicated and sorted.
func normalizeBatchIDs(raw json.RawMessage) ([]uint64, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	if len(items) == 0 || len(items) > maxIDs {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	ids := make([]uint64, 0, len(items))
	for _, item := range items {
		v, ok := strictPosInt(item)
		if !ok || v > maxID {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		ids = append(ids, v)
	}

	seen := make(map[uint64]struct{}, len(ids))
	dedup := ids[:0]
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		dedup = append(dedup, id)
	}
	sort.Slice(dedup, func(i, j int) bool { return dedup[i] < dedup[j] })
	return dedup, nil
}

// strictPosInt mirrors v11 ConcernsStrictIntegers::strictPosInt: only a JSON
// integer (no fraction/exponent/negative) or a pure-digit string without a
// leading zero (except "0" itself) that is strictly positive. It returns the
// value and whether it qualified; the maxID cap is applied by the caller.
func strictPosInt(raw json.RawMessage) (uint64, bool) {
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
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil || v == 0 {
			return 0, false
		}
		return v, true
	case '-', '.', 'e', 'E':
		// Negative, leading-dot and exponent numbers never decode to a PHP int.
		return 0, false
	default:
		// A JSON number that decodes to a PHP int is pure digits: any '.', 'e'
		// or 'E' would make it a float. JSON forbids leading zeros in numbers.
		if !isDigits(string(t)) {
			return 0, false
		}
		v, err := strconv.ParseUint(string(t), 10, 64)
		if err != nil || v == 0 {
			return 0, false
		}
		return v, true
	}
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit
// (PHP ctype_digit on a single-byte-safe subset).
func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// validFilter mirrors v11 parseBatchRequest's filter shape check: a JSON object
// is always accepted; a JSON array is accepted only when empty (both {} and []
// decode to PHP's empty array and mean "no filter"); scalars and null are
// rejected.
func validFilter(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return false
	}
	switch t[0] {
	case '{':
		return true
	case '[':
		var arr []json.RawMessage
		if err := json.Unmarshal(t, &arr); err != nil {
			return false
		}
		return len(arr) == 0
	default:
		return false
	}
}

// fieldName returns the request key for the failure envelope `field` only when
// it is identifier-shaped, else "" (v11 RequestKeyName::forField).
func fieldName(k string) string {
	if fieldNameRe.MatchString(k) {
		return k
	}
	return ""
}
