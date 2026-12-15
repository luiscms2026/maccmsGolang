package playfail

import (
	"encoding/json"
	"strings"
	"testing"
)

// norm runs Normalize on a JSON object literal and fails the test on error.
func norm(t *testing.T, body string) Report {
	t.Helper()
	r, err := Normalize(json.RawMessage(body))
	if err != nil {
		t.Fatalf("Normalize(%s) err = %v, want nil", body, err)
	}
	return r
}

// normLegacy runs NormalizeLegacy on a JSON object literal and fails the test
// on error.
func normLegacy(t *testing.T, pathVodID int, body string) Report {
	t.Helper()
	r, err := NormalizeLegacy(pathVodID, json.RawMessage(body))
	if err != nil {
		t.Fatalf("NormalizeLegacy(%d, %s) err = %v, want nil", pathVodID, body, err)
	}
	return r
}

// wantCode asserts Normalize rejects body with the given machine code.
func wantCode(t *testing.T, body, code string) {
	t.Helper()
	_, err := Normalize(json.RawMessage(body))
	if err == nil {
		t.Fatalf("Normalize(%s) = nil, want %q", body, code)
	}
	if got := ValidationCode(err); got != code {
		t.Fatalf("Normalize(%s) code = %q, want %q (err=%v)", body, got, code, err)
	}
}

// wantCodeLegacy asserts NormalizeLegacy rejects body with the given code.
func wantCodeLegacy(t *testing.T, pathVodID int, body, code string) {
	t.Helper()
	_, err := NormalizeLegacy(pathVodID, json.RawMessage(body))
	if err == nil {
		t.Fatalf("NormalizeLegacy(%d, %s) = nil, want %q", pathVodID, body, code)
	}
	if got := ValidationCode(err); got != code {
		t.Fatalf("NormalizeLegacy(%d, %s) code = %q, want %q (err=%v)", pathVodID, body, got, code, err)
	}
}

func TestNormalizeValid(t *testing.T) {
	cases := []struct {
		name string
		body string
		want Report
	}{
		{
			name: "fail",
			body: `{"vod_id":1,"sid":1,"nid":3,"event":"fail"}`,
			want: Report{VodID: 1, SID: 1, NID: 3, Event: EventFail},
		},
		{
			name: "switch with reason",
			body: `{"vod_id":5,"sid":2,"nid":0,"event":"switch","reason":"timeout"}`,
			want: Report{VodID: 5, SID: 2, NID: 0, Event: EventSwitch, Reason: ReasonTimeout},
		},
		{
			name: "zero ids accepted by shared strict-uint (routeExists rejects later)",
			body: `{"vod_id":0,"sid":0,"nid":0,"event":"fail"}`,
			want: Report{VodID: 0, SID: 0, NID: 0, Event: EventFail},
		},
		{
			name: "digit strings accepted",
			body: `{"vod_id":"7","sid":"1","nid":"3","event":"fail"}`,
			want: Report{VodID: 7, SID: 1, NID: 3, Event: EventFail},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := norm(t, tc.body); got != tc.want {
				t.Fatalf("Normalize(%s) = %+v, want %+v", tc.body, got, tc.want)
			}
		})
	}
}

func TestNormalizeRejectsUnknownKey(t *testing.T) {
	for _, body := range []string{
		`{"vod_id":1,"sid":1,"nid":3,"event":"fail","foo":1}`,
		`{"vod_id":1,"sid":1,"nid":3,"event":"fail","reason":null}`,
		`{"vod_id":1,"sid":1,"nid":3,"event":"fail","extra_key":"x"}`,
	} {
		wantCode(t, body, CodeValidationFailed)
	}
}

func TestNormalizeRejectsMissingRequired(t *testing.T) {
	for _, body := range []string{
		`{"sid":1,"nid":3,"event":"fail"}`,          // no vod_id
		`{"vod_id":1,"nid":3,"event":"fail"}`,       // no sid
		`{"vod_id":1,"sid":1,"event":"fail"}`,       // no nid
		`{"vod_id":1,"sid":1,"nid":3}`,              // no event
		`{"vod_id":1,"sid":1,"nid":3,"event":null}`, // event present but null
		`{}`, // nothing
	} {
		wantCode(t, body, CodeValidationFailed)
	}
}

func TestNormalizeRejectsNonObjectBody(t *testing.T) {
	for _, body := range []string{
		`[1,2,3]`,
		`"fail"`,
		`123`,
		`true`,
		`null`,
		``,
		`   `,
	} {
		wantCode(t, body, CodeValidationFailed)
	}
}

func TestNormalizeStrictUint(t *testing.T) {
	// Each value is injected as vod_id in an otherwise-valid request.
	bad := []string{
		`1.5`,     // float
		`"1.5"`,   // non-digit string
		`"1e3"`,   // exponent string
		`"01"`,    // leading zero
		`-1`,      // negative
		`"+1"`,    // leading plus
		`".5"`,    // leading dot
		`"abc"`,   // non-numeric string
		`true`,    // bool
		`null`,    // null
		`""`,      // empty string
		`[1]`,     // array
		`{"a":1}`, // object
	}
	for _, v := range bad {
		wantCode(t, `{"vod_id":`+v+`,"sid":1,"nid":3,"event":"fail"}`, CodeValidationFailed)
	}

	// Counter-examples: strict uint values that must be accepted.
	good := []string{`0`, `1`, `42`, `"0"`, `"7"`, `"255"`}
	for _, v := range good {
		got := norm(t, `{"vod_id":`+v+`,"sid":1,"nid":3,"event":"fail"}`)
		if got.VodID < 0 {
			t.Fatalf("vod_id %s rejected, want accepted", v)
		}
	}
}

func TestNormalizeEvent(t *testing.T) {
	for _, v := range []string{`"foo"`, `"FAIL"`, `"Switch"`, `0`, `1`, `true`, `null`, `"fail "`, `""`, `["fail"]`} {
		wantCode(t, `{"vod_id":1,"sid":1,"nid":3,"event":`+v+`}`, CodeValidationFailed)
	}
	if got := norm(t, `{"vod_id":1,"sid":1,"nid":3,"event":"switch"}`); got.Event != EventSwitch {
		t.Fatalf("event switch = %v, want EventSwitch", got.Event)
	}
}

func TestNormalizeReason(t *testing.T) {
	for _, v := range []string{`"other"`, `""`, `0`, `true`, `null`, `["error"]`, `" error"`} {
		wantCode(t, `{"vod_id":1,"sid":1,"nid":3,"event":"fail","reason":`+v+`}`, CodeValidationFailed)
	}
	for _, r := range []string{ReasonError, ReasonTimeout, ReasonScriptLoad} {
		got := norm(t, `{"vod_id":1,"sid":1,"nid":3,"event":"fail","reason":"`+r+`"}`)
		if got.Reason != r {
			t.Fatalf("reason = %q, want %q", got.Reason, r)
		}
	}
}

func TestLegacyValid(t *testing.T) {
	cases := []struct {
		name   string
		pathID int
		body   string
		want   Report
	}{
		{
			name:   "basic",
			pathID: 9,
			body:   `{"sid":1,"nid":3,"event":"fail"}`,
			want:   Report{VodID: 9, SID: 1, NID: 3, Event: EventFail},
		},
		{
			name:   "whole line nid=0",
			pathID: 9,
			body:   `{"sid":2,"nid":0,"event":"switch"}`,
			want:   Report{VodID: 9, SID: 2, NID: 0, Event: EventSwitch},
		},
		{
			name:   "reason allowed",
			pathID: 9,
			body:   `{"sid":1,"nid":3,"event":"fail","reason":"script_load"}`,
			want:   Report{VodID: 9, SID: 1, NID: 3, Event: EventFail, Reason: ReasonScriptLoad},
		},
		{
			name:   "bounds accepted",
			pathID: 9,
			body:   `{"sid":255,"nid":65535,"event":"fail"}`,
			want:   Report{VodID: 9, SID: 255, NID: 65535, Event: EventFail},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normLegacy(t, tc.pathID, tc.body); got != tc.want {
				t.Fatalf("NormalizeLegacy(%d, %s) = %+v, want %+v", tc.pathID, tc.body, got, tc.want)
			}
		})
	}
}

func TestLegacyPathWinsOverBodyVodID(t *testing.T) {
	// The path vod_id always overrides any body vod_id (v11 array_merge order),
	// even when the body's value would otherwise be invalid.
	got := normLegacy(t, 2, `{"vod_id":999,"sid":1,"nid":0,"event":"switch"}`)
	if got.VodID != 2 {
		t.Fatalf("VodID = %d, want 2 (path must win)", got.VodID)
	}
	got = normLegacy(t, 2, `{"vod_id":"not-an-int","sid":1,"nid":0,"event":"fail"}`)
	if got.VodID != 2 || got.Event != EventFail {
		t.Fatalf("NormalizeLegacy(2, spoofed vod_id) = %+v, want VodID 2 EventFail", got)
	}
}

func TestLegacyRangeChecks(t *testing.T) {
	wantCodeLegacy(t, 1, `{"sid":256,"nid":3,"event":"fail"}`, CodeValidationFailed)
	wantCodeLegacy(t, 1, `{"sid":1,"nid":65536,"event":"fail"}`, CodeValidationFailed)
	// The new endpoint has no range caps in v11 report(); out-of-range values
	// pass shape validation there and fail routeExists instead.
	if got := norm(t, `{"vod_id":1,"sid":256,"nid":65536,"event":"fail"}`); got.SID != 256 || got.NID != 65536 {
		t.Fatalf("Normalize(out-of-range) = %+v, want SID 256 NID 65536 (no caps in report())", got)
	}
}

func TestLegacyRejectsMissing(t *testing.T) {
	for _, body := range []string{
		`{"nid":3,"event":"fail"}`, // no sid
		`{"sid":1,"event":"fail"}`, // no nid
		`{"sid":1,"nid":3}`,        // no event
		`{"sid":null,"nid":3,"event":"fail"}`,
		`{"sid":"","nid":3,"event":"fail"}`,
		`{}`,
	} {
		wantCodeLegacy(t, 1, body, CodeValidationFailed)
	}
}

func TestLegacyRejectsUnknownKey(t *testing.T) {
	// Unknown keys pass VodPlayFailValidate but are rejected by the shared
	// report() validation after the merge.
	wantCodeLegacy(t, 1, `{"sid":1,"nid":3,"event":"fail","foo":1}`, CodeValidationFailed)
}

func TestLegacyRejectsNonObjectBody(t *testing.T) {
	for _, body := range []string{`[1,2]`, `"x"`, `1`, `null`, ``} {
		wantCodeLegacy(t, 1, body, CodeValidationFailed)
	}
}

func TestSharedConvergence(t *testing.T) {
	// The two entries must normalize the same logical report to the identical
	// Report — this is the core "no back door" guarantee.
	newEntry := norm(t, `{"vod_id":5,"sid":2,"nid":0,"event":"switch","reason":"error"}`)
	legacy := normLegacy(t, 5, `{"sid":2,"nid":0,"event":"switch","reason":"error"}`)
	if newEntry != legacy {
		t.Fatalf("Normalize = %+v, NormalizeLegacy = %+v, want identical", newEntry, legacy)
	}
}

func TestReportMethods(t *testing.T) {
	fail := Report{VodID: 1, SID: 2, NID: 3, Event: EventFail}
	sw := Report{VodID: 1, SID: 2, NID: 3, Event: EventSwitch}

	if fail.Member() != "1:2:3" || sw.Member() != "1:2:3" {
		t.Fatalf("Member() = %q / %q, want 1:2:3", fail.Member(), sw.Member())
	}
	if fail.CounterField() != "fail_count" || sw.CounterField() != "switch_count" {
		t.Fatalf("CounterField() = %q / %q, want fail_count / switch_count", fail.CounterField(), sw.CounterField())
	}
	if !fail.RecordsFail() || sw.RecordsFail() {
		t.Fatalf("RecordsFail() = %v / %v, want true / false", fail.RecordsFail(), sw.RecordsFail())
	}
}

func TestTruncateIP(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"192.168.1.1", "192.168.1.1"},
		{"2001:db8::1", "2001:db8::1"},
		{strings.Repeat("a", 45), strings.Repeat("a", 45)},
		{strings.Repeat("b", 46), strings.Repeat("b", 45)},
		{strings.Repeat("c", 100), strings.Repeat("c", 45)},
	}
	for _, tc := range cases {
		if got := TruncateIP(tc.in); got != tc.want {
			t.Fatalf("TruncateIP(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
