package themepreview

import (
	"strings"
	"testing"
)

const testSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestIssueVerifyRoundTrip verifies a minted token verifies for the same theme
// and carries the v11 "exp.theme.sig" shape (10-digit exp, sanitized theme, 32
// hex sig).
func TestIssueVerifyRoundTrip(t *testing.T) {
	const now = int64(1750000000)
	tok, exp, ok := issueToken("my_theme", testSecret, now, DefaultTTL)
	if !ok {
		t.Fatal("issueToken returned ok=false")
	}
	if exp != now+DefaultTTL {
		t.Fatalf("expiresAt = %d, want %d", exp, now+DefaultTTL)
	}
	if !verifyToken(tok, "my_theme", testSecret, now) {
		t.Fatalf("verifyToken(%q) = false, want true", tok)
	}

	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q has %d parts, want 3", tok, len(parts))
	}
	if len(parts[0]) != 10 || !isAllDigits(parts[0]) {
		t.Fatalf("exp part %q is not 10 digits", parts[0])
	}
	if parts[1] != "my_theme" {
		t.Fatalf("theme part = %q, want my_theme", parts[1])
	}
	if len(parts[2]) != 32 {
		t.Fatalf("sig part %q has length %d, want 32", parts[2], len(parts[2]))
	}
	for _, c := range parts[2] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			t.Fatalf("sig part %q contains non-hex char %q", parts[2], c)
		}
	}
}

// TestVerifyRejects verifies every invalid-token branch of the v11 verify
// contract returns false: empty token/secret, wrong part count, non-digit exp,
// expired exp, exp==now boundary, empty theme, wrong sig length, theme
// mismatch, tampered sig and wrong secret.
func TestVerifyRejects(t *testing.T) {
	const now = int64(1750000000)
	valid := func() string {
		tok, _, ok := issueToken("sample", testSecret, now, DefaultTTL)
		if !ok {
			t.Fatal("issueToken failed")
		}
		return tok
	}

	cases := []struct {
		name          string
		token         string
		expectedTheme string
		secret        string
		now           int64
	}{
		{name: "empty_token", token: "", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "empty_secret", token: valid(), expectedTheme: "sample", secret: "", now: now},
		{name: "wrong_part_count", token: "1.2", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "extra_dots", token: "1750007200.sample.deadbeef.deadbeef.deadbeef.deadbeef", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "non_digit_exp", token: "abc.sample.aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "signed_exp", token: "+1750007200.sample.aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "expired", token: mustIssue(t, "sample", testSecret, now-10000, 300), expectedTheme: "sample", secret: testSecret, now: now},
		{name: "empty_theme", token: "1750007200..aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "sig_wrong_length", token: "1750007200.sample.abc", expectedTheme: "sample", secret: testSecret, now: now},
		{name: "theme_mismatch", token: valid(), expectedTheme: "other", secret: testSecret, now: now},
		{name: "tampered_sig", token: tampered(valid()), expectedTheme: "sample", secret: testSecret, now: now},
		{name: "wrong_secret", token: valid(), expectedTheme: "sample", secret: "another-secret", now: now},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := verifyToken(tc.token, tc.expectedTheme, tc.secret, tc.now); got {
				t.Fatalf("verifyToken = true, want false")
			}
		})
	}

	// exp == now is NOT expired (v11: exp < now is expired, equal is not).
	tok, _, _ := issueToken("sample", testSecret, now, 0) // 0 clamps to MinTTL
	if !verifyToken(tok, "sample", testSecret, now+MinTTL) {
		t.Fatal("verifyToken at exp==now returned false, want true (equal is not expired)")
	}
	if verifyToken(tok, "sample", testSecret, now+MinTTL+1) {
		t.Fatal("verifyToken at exp<now returned true, want false")
	}
}

// TestCleanTheme verifies sanitization strips every byte outside [A-Za-z0-9_-]
// (v11 cleanTheme), including the "../" traversal and multibyte bytes.
func TestCleanTheme(t *testing.T) {
	cases := map[string]string{
		"sample":     "sample",
		"my_theme-1": "my_theme-1",
		"../evil":    "evil",
		"a b":        "ab",
		"中文/name":    "name",
		"!@#a_b":     "a_b",
	}
	for in, want := range cases {
		if got := cleanTheme(in); got != want {
			t.Fatalf("cleanTheme(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestTTLClamp verifies the TTL is clamped to [300, 86400].
func TestTTLClamp(t *testing.T) {
	if got := clampTTL(1); got != MinTTL {
		t.Fatalf("clampTTL(1) = %d, want %d", got, MinTTL)
	}
	if got := clampTTL(DefaultTTL); got != DefaultTTL {
		t.Fatalf("clampTTL(DefaultTTL) = %d, want %d", got, DefaultTTL)
	}
	if got := clampTTL(999999); got != MaxTTL {
		t.Fatalf("clampTTL(999999) = %d, want %d", got, MaxTTL)
	}
}

func mustIssue(t *testing.T, theme, secret string, now, ttl int64) string {
	t.Helper()
	tok, _, ok := issueToken(theme, secret, now, ttl)
	if !ok {
		t.Fatalf("issueToken(%q) failed", theme)
	}
	return tok
}

func tampered(tok string) string {
	last := tok[len(tok)-1]
	if last == '0' {
		return tok[:len(tok)-1] + "1"
	}
	return tok[:len(tok)-1] + "0"
}
