package adclick

import (
	"encoding/base64"
	"strings"
	"testing"
)

const testSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestEncryptParseRoundTrip verifies the codec round-trips a valid payload and
// that the wire format carries the MACENC1 prefix (the exact v11 layout:
// base64 of iv+tag+ciphertext under an AES key derived from sha256(secret)).
func TestEncryptParseRoundTrip(t *testing.T) {
	p := Payload{ID: 42, Slot: "home_grid_h", TS: 1750000020}
	tok, err := Encrypt(testSecret, p)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !strings.HasPrefix(tok, Prefix) {
		t.Fatalf("token %q missing %q prefix", tok, Prefix)
	}

	got := Parse(tok, testSecret)
	if got == nil {
		t.Fatal("Parse returned nil, want the round-tripped payload")
	}
	if *got != p {
		t.Fatalf("Parse = %+v, want %+v", *got, p)
	}
}

// TestParseRejects verifies every invalid-token branch of the v11
// mac_ad_click_parse contract returns nil: wrong prefix, un-decodable base64,
// wrong secret, tampered ciphertext, structurally wrong JSON, and out-of-range
// id/slot/ts values.
func TestParseRejects(t *testing.T) {
	valid := func() Payload { return Payload{ID: 7, Slot: "type_carousel", TS: 1700000000} }

	cases := []struct {
		name  string
		token func(t *testing.T) string
	}{
		{
			name:  "plain_string_without_prefix",
			token: func(t *testing.T) string { return "not-a-token" },
		},
		{
			name:  "prefix_only_empty_payload",
			token: func(t *testing.T) string { return Prefix },
		},
		{
			name: "invalid_base64",
			token: func(t *testing.T) string {
				return Prefix + "!!!not-base64!!!"
			},
		},
		{
			name: "wrong_secret_auth_fails",
			token: func(t *testing.T) string {
				tok, err := Encrypt(testSecret, valid())
				if err != nil {
					t.Fatalf("Encrypt: %v", err)
				}
				// Parse with a different secret must fail GCM auth.
				return tok
			},
		},
		{
			name: "tampered_ciphertext",
			token: func(t *testing.T) string {
				tok, err := Encrypt(testSecret, valid())
				if err != nil {
					t.Fatalf("Encrypt: %v", err)
				}
				raw, err := base64.StdEncoding.DecodeString(tok[len(Prefix):])
				if err != nil {
					t.Fatalf("decode: %v", err)
				}
				raw[len(raw)-1] ^= 0x01
				return Prefix + base64.StdEncoding.EncodeToString(raw)
			},
		},
		{
			name: "plaintext_not_json",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte("hello"))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "json_array_not_object",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`[1,2,3]`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "missing_id",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"slot":"type_carousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "id_zero",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":0,"slot":"type_carousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "id_negative",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":-1,"slot":"type_carousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "id_string",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":"7","slot":"type_carousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "id_float",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7.5,"slot":"type_carousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "missing_slot",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "slot_uppercase",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"TypeCarousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "slot_with_dash",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"type-carousel","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "slot_empty",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "slot_33_chars",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"`+strings.Repeat("a", 33)+`","ts":1700000000}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "missing_ts",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"type_carousel"}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "ts_zero",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"type_carousel","ts":0}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
		{
			name: "ts_string",
			token: func(t *testing.T) string {
				tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"type_carousel","ts":"1700000000"}`))
				if err != nil {
					t.Fatalf("encryptRaw: %v", err)
				}
				return tok
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := tc.token(t)
			// wrong_secret case uses a token encrypted with testSecret but the
			// assertion runs against a different secret below.
			if tc.name == "wrong_secret_auth_fails" {
				if got := Parse(token, "a-completely-different-secret"); got != nil {
					t.Fatalf("Parse with wrong secret = %+v, want nil", *got)
				}
				return
			}
			if got := Parse(token, testSecret); got != nil {
				t.Fatalf("Parse = %+v, want nil", *got)
			}
		})
	}
}

// TestParseAllowsExtraKeys verifies v11's behaviour of ignoring JSON keys
// beyond id/slot/ts (mac_ad_click_parse checks only the three required keys).
func TestParseAllowsExtraKeys(t *testing.T) {
	tok, err := encryptRaw(testSecret, []byte(`{"id":7,"slot":"type_carousel","ts":1700000000,"extra":{"nested":true}}`))
	if err != nil {
		t.Fatalf("encryptRaw: %v", err)
	}
	got := Parse(tok, testSecret)
	if got == nil {
		t.Fatal("Parse returned nil, want payload (extra keys must be ignored)")
	}
	want := Payload{ID: 7, Slot: "type_carousel", TS: 1700000000}
	if *got != want {
		t.Fatalf("Parse = %+v, want %+v", *got, want)
	}
}
