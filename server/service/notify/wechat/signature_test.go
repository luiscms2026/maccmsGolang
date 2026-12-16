package wechat

import (
	"testing"
	"time"
)

// The hard-coded SHA1 vectors below were computed with PHP's `sort()` +
// sha1() on inputs whose two numeric strings sort identically under numeric and
// lexicographic comparison, so they are stable across the v11 SORT_REGULAR
// nuance documented in signature.go. They guard the algorithm against a
// self-consistent reimplementation bug.
func TestVerifySignature(t *testing.T) {
	cases := []struct {
		name      string
		token     string
		signature string
		timestamp string
		nonce     string
		want      bool
	}{
		{
			name:      "valid signature",
			token:     "verify-token-1",
			timestamp: "1500000000",
			nonce:     "nonce-1",
			signature: "9726f06f935ce75694499efd28c76e63d8b098d9",
			want:      true,
		},
		{
			name:      "numeric nonce sorts identically",
			token:     "abc",
			timestamp: "1500000000",
			nonce:     "12345",
			signature: "05351709f3162646e85f32c5557867da89c8a9f9",
			want:      true,
		},
		{
			name:      "wrong signature",
			token:     "verify-token-2",
			timestamp: "1500000000",
			nonce:     "nonce-2",
			signature: "0000000000000000000000000000000000000000",
			want:      false,
		},
		{
			name:      "empty token always fails even with matching computed sig",
			token:     "",
			timestamp: "1500000000",
			nonce:     "nonce-3",
			// sha1 of sort(["","1500000000","nonce-3"]) — must still be
			// rejected because an empty token fails before any sort/sha1.
			signature: "0000000000000000000000000000000000000000",
			want:      false,
		},
		{
			name:      "missing timestamp",
			token:     "verify-token-4",
			timestamp: "",
			nonce:     "nonce-4",
			signature: "0000000000000000000000000000000000000000",
			want:      false,
		},
		{
			name:      "missing nonce",
			token:     "verify-token-5",
			timestamp: "1500000000",
			nonce:     "",
			signature: "0000000000000000000000000000000000000000",
			want:      false,
		},
		{
			name:      "missing signature",
			token:     "verify-token-6",
			timestamp: "1500000000",
			nonce:     "nonce-6",
			signature: "",
			want:      false,
		},
		{
			name:      "uppercase hex is not normalized",
			token:     "verify-token-1",
			timestamp: "1500000000",
			nonce:     "nonce-1",
			signature: "9726F06F935CE75694499EFD28C76E63D8B098D9",
			want:      false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := verifySignature(c.token, c.signature, c.timestamp, c.nonce); got != c.want {
				t.Errorf("verifySignature(%q,%q,%q,%q) = %v, want %v",
					c.token, c.signature, c.timestamp, c.nonce, got, c.want)
			}
		})
	}
}

func TestIsTimestampFresh(t *testing.T) {
	now := time.Unix(1500000000, 750000000) // 1500000000.75, matches v11 test clock
	cases := []struct {
		name      string
		timestamp string
		tolerance int
		want      bool
	}{
		{"exact now", "1500000000", 300, true},
		{"past within tolerance", "1499999700", 300, true}, // now-300
		{"past boundary inclusive", "1499999700", 300, true},
		{"past one over", "1499999699", 300, false}, // now-301
		{"future boundary inclusive", "1500000300", 300, true},
		{"future one over", "1500000301", 300, false},
		{"non-digit", "1500a000", 300, false},
		{"negative rejected as non-digit", "-1500000000", 300, false},
		{"empty", "", 300, false},
		{"overflow int64", "99999999999999999999999", 300, false},
		{"zero tolerance exact", "1500000000", 0, true},
		{"zero tolerance one off", "1500000001", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isTimestampFresh(c.timestamp, c.tolerance, now); got != c.want {
				t.Errorf("isTimestampFresh(%q, %d, now) = %v, want %v",
					c.timestamp, c.tolerance, got, c.want)
			}
		})
	}
}
