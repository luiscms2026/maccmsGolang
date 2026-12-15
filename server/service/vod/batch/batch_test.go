package batch

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// req decodes a JSON object literal into a Request, failing the test on
// malformed input.
func req(t *testing.T, body string) Request {
	t.Helper()
	var r Request
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("unmarshal %q: %v", body, err)
	}
	return r
}

// wantCode asserts Validate returns a *ValidationError with the given code and
// (when field is non-empty) the given field.
func wantCode(t *testing.T, body, code, field string) {
	t.Helper()
	_, err := Validate(req(t, body))
	if err == nil {
		t.Fatalf("Validate(%s) = nil, want %q", body, code)
	}
	if got := ValidationCode(err); got != code {
		t.Fatalf("Validate(%s) code = %q, want %q", body, got, code)
	}
	var ve *ValidationError
	if field != "" {
		if !asValidation(err, &ve) {
			t.Fatalf("Validate(%s) error is not *ValidationError: %T", body, err)
		}
		if ve.Field != field {
			t.Fatalf("Validate(%s) field = %q, want %q", body, ve.Field, field)
		}
	}
}

func asValidation(err error, target **ValidationError) bool {
	for err != nil {
		if ve, ok := err.(*ValidationError); ok {
			*target = ve
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestTargetMutualExclusion(t *testing.T) {
	cases := []string{
		`{}`,                         // neither target
		`{"recycle": true}`,          // neither target, but has an action
		`{"ids": [1], "filter": {}}`, // both targets
		`{"ids": [1], "filter": {"type_id": 1}, "recycle": true}`,
	}
	for _, c := range cases {
		wantCode(t, c, CodeTargetInvalid, "")
	}
}

func TestOpRequired(t *testing.T) {
	cases := []string{
		`{"ids": [1]}`,
		`{"filter": {}}`,
		`{"ids": [1, 2, 3]}`,
	}
	for _, c := range cases {
		wantCode(t, c, CodeOpRequired, "")
	}
}

func TestOpConflict(t *testing.T) {
	cases := []string{
		// recycle combined with another action (set).
		`{"ids": [1], "recycle": true, "set": {"level": 1}}`,
		// restore combined with replace.
		`{"filter": {}, "restore": true, "replace": {"field": "name", "search": "a", "replace": "b"}}`,
		// delete combined with a flag op.
		`{"ids": [1], "delete": true, "remove_play_flag": "x"}`,
		// recycle + restore together.
		`{"ids": [1], "recycle": true, "restore": true}`,
		// delete + restore + set.
		`{"ids": [1], "delete": true, "restore": true, "set": {"level": 1}}`,
	}
	for _, c := range cases {
		wantCode(t, c, CodeOpConflict, "")
	}
}

func TestDeleteTooMany(t *testing.T) {
	// v11 parity: the generic ids cap (normalizeBatchIds, maxIDs=1000) fires
	// before the delete cap (BATCH_MAX_DELETE, also 1000). An ids-mode delete
	// with 1001 ids is therefore rejected as validation_failed, not
	// vod_batch_too_many — the delete cap is unreachable through the public
	// path (see validateDeleteCap).
	var b strings.Builder
	b.WriteString(`{"ids": [1`)
	for i := 2; i <= 1001; i++ {
		fmt.Fprintf(&b, ",%d", i)
	}
	b.WriteString(`], "delete": true}`)
	wantCode(t, b.String(), CodeValidationFailed, "")

	// Exactly 1000 ids with delete is allowed (at the cap, not over it).
	var ok strings.Builder
	ok.WriteString(`{"ids": [1`)
	for i := 2; i <= 1000; i++ {
		fmt.Fprintf(&ok, ",%d", i)
	}
	ok.WriteString(`], "delete": true}`)
	p, err := Validate(req(t, ok.String()))
	if err != nil {
		t.Fatalf("Validate(1000 ids + delete) = %v, want nil", err)
	}
	if !p.Delete || len(p.IDs) != 1000 {
		t.Fatalf("Validate(1000 ids + delete): delete=%v len=%d, want true 1000", p.Delete, len(p.IDs))
	}
}

func TestDeleteCapGuard(t *testing.T) {
	// The v11 BATCH_MAX_DELETE rule, tested directly so the vod_batch_too_many
	// code path is covered (it is unreachable via Validate, see TestDeleteTooMany).
	over := make([]uint64, 1001)
	if err := validateDeleteCap(true, over); ValidationCode(err) != CodeTooMany {
		t.Fatalf("validateDeleteCap(delete, 1001) = %v, want %q", err, CodeTooMany)
	}
	if err := validateDeleteCap(true, make([]uint64, 1000)); err != nil {
		t.Fatalf("validateDeleteCap(delete, 1000) = %v, want nil", err)
	}
	if err := validateDeleteCap(false, over); err != nil {
		t.Fatalf("validateDeleteCap(non-delete, 1001) = %v, want nil (cap only guards delete)", err)
	}
}

func TestUnknownKey(t *testing.T) {
	wantCode(t, `{"ids": [1], "recycle": true, "bogus": 1}`, CodeValidationFailed, "bogus")

	// A non-identifier key is not reflected back in field (issue #1719).
	_, err := Validate(req(t, `{"ids": [1], "recycle": true, "a b": 1}`))
	if err == nil {
		t.Fatal("Validate() = nil, want validation_failed")
	}
	if got := ValidationCode(err); got != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", got, CodeValidationFailed)
	}
	var ve *ValidationError
	if !asValidation(err, &ve) {
		t.Fatalf("error is not *ValidationError: %T", err)
	}
	if ve.Field != "" {
		t.Fatalf("field = %q, want empty (non-identifier key must not be reflected)", ve.Field)
	}
}

func TestOpFlagMustBeTrue(t *testing.T) {
	cases := []string{
		`{"ids": [1], "recycle": false}`,
		`{"ids": [1], "recycle": 1}`,
		`{"ids": [1], "restore": "true"}`,
		`{"ids": [1], "delete": null}`,
	}
	for _, c := range cases {
		wantCode(t, c, CodeValidationFailed, "")
	}
}

func TestIDsStrictValidation(t *testing.T) {
	cases := []string{
		`{"ids": [], "recycle": true}`,           // empty list
		`{"ids": [0], "recycle": true}`,          // zero is not positive
		`{"ids": [1.5], "recycle": true}`,        // float number
		`{"ids": ["1.5"], "recycle": true}`,      // numeric-looking string
		`{"ids": ["1e3"], "recycle": true}`,      // exponent string
		`{"ids": ["1abc"], "recycle": true}`,     // non-digit string
		`{"ids": [-1], "recycle": true}`,         // negative
		`{"ids": ["-1"], "recycle": true}`,       // negative string
		`{"ids": ["007"], "recycle": true}`,      // leading zero string
		`{"ids": ["0"], "recycle": true}`,        // "0" string is not positive
		`{"ids": [4294967296], "recycle": true}`, // exceeds uint32 column width
		`{"ids": {"a": 1}, "recycle": true}`,     // object, not a list
		`{"ids": "1", "recycle": true}`,          // scalar, not a list
		`{"ids": [1, 1.5], "recycle": true}`,     // mixed valid/invalid
	}
	for _, c := range cases {
		wantCode(t, c, CodeValidationFailed, "")
	}
}

func TestFilterShapeValidation(t *testing.T) {
	cases := []string{
		`{"filter": [1], "recycle": true}`,  // non-empty list rejected
		`{"filter": "x", "recycle": true}`,  // scalar rejected
		`{"filter": null, "recycle": true}`, // null rejected
		`{"filter": 5, "recycle": true}`,    // number rejected
	}
	for _, c := range cases {
		wantCode(t, c, CodeValidationFailed, "")
	}

	// Empty array and empty object are both accepted as "no filter" (v11: {} and
	// [] both decode to PHP's empty array).
	for _, c := range []string{`{"filter": [], "recycle": true}`, `{"filter": {}, "recycle": true}`} {
		p, err := Validate(req(t, c))
		if err != nil {
			t.Fatalf("Validate(%s) = %v, want nil", c, err)
		}
		if p.Filter == nil || !p.Recycle {
			t.Fatalf("Validate(%s): filter=%v recycle=%v, want filter set and recycle true", c, p.Filter, p.Recycle)
		}
	}
}

func TestValidateSuccess(t *testing.T) {
	t.Run("ids mode dedupes and sorts", func(t *testing.T) {
		p, err := Validate(req(t, `{"ids": [3, 1, 2, 1, 3], "recycle": true}`))
		if err != nil {
			t.Fatalf("Validate = %v, want nil", err)
		}
		if want := []uint64{1, 2, 3}; !reflect.DeepEqual(p.IDs, want) {
			t.Fatalf("IDs = %v, want %v", p.IDs, want)
		}
		if !p.Recycle || p.Restore || p.Delete {
			t.Fatalf("flags = recycle=%v restore=%v delete=%v, want only recycle", p.Recycle, p.Restore, p.Delete)
		}
		if p.Filter != nil || p.HasSet {
			t.Fatalf("unexpected filter=%v hasSet=%v", p.Filter, p.HasSet)
		}
	})

	t.Run("set-only action", func(t *testing.T) {
		p, err := Validate(req(t, `{"ids": [7], "set": {"level": 2}}`))
		if err != nil {
			t.Fatalf("Validate = %v, want nil", err)
		}
		if !p.HasSet || p.Recycle || p.Restore || p.Delete {
			t.Fatalf("unexpected flags: %+v", p)
		}
		if !reflect.DeepEqual(p.IDs, []uint64{7}) {
			t.Fatalf("IDs = %v, want [7]", p.IDs)
		}
	})

	t.Run("filter mode keeps raw filter", func(t *testing.T) {
		p, err := Validate(req(t, `{"filter": {"type_id": 1}, "replace": {"field": "name", "search": "x", "replace": "y"}}`))
		if err != nil {
			t.Fatalf("Validate = %v, want nil", err)
		}
		if !p.HasReplace || p.IDs != nil {
			t.Fatalf("unexpected parsed: %+v", p)
		}
		if string(p.Filter) != `{"type_id": 1}` {
			t.Fatalf("Filter = %q, want raw object", string(p.Filter))
		}
	})

	t.Run("multiple non-exclusive actions allowed", func(t *testing.T) {
		p, err := Validate(req(t, `{"ids": [1], "set": {"level": 1}, "remove_play_flag": "a"}`))
		if err != nil {
			t.Fatalf("Validate = %v, want nil", err)
		}
		if !p.HasSet || !p.HasRemovePlayFlag {
			t.Fatalf("unexpected flags: %+v", p)
		}
	})
}

func TestStrictPosIntDirect(t *testing.T) {
	cases := []struct {
		raw  string
		want uint64
		ok   bool
	}{
		{`1`, 1, true},
		{`4294967295`, 4294967295, true},
		{`"1"`, 1, true},
		{`"4294967295"`, 4294967295, true},
		{`0`, 0, false},      // not positive
		{`"0"`, 0, false},    // not positive
		{`1.0`, 0, false},    // float
		{`1.5`, 0, false},    // float
		{`1e3`, 0, false},    // exponent
		{`-1`, 0, false},     // negative
		{`"-1"`, 0, false},   // negative string
		{`"1.5"`, 0, false},  // float string
		{`"1e3"`, 0, false},  // exponent string
		{`"007"`, 0, false},  // leading zero
		{`""`, 0, false},     // empty
		{`"1abc"`, 0, false}, // non-digit
		{`true`, 0, false},   // boolean
		{`null`, 0, false},   // null
	}
	for _, c := range cases {
		got, ok := strictPosInt(json.RawMessage(c.raw))
		if ok != c.ok || got != c.want {
			t.Errorf("strictPosInt(%s) = (%d, %v), want (%d, %v)", c.raw, got, ok, c.want, c.ok)
		}
	}
}
