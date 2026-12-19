package update

import (
	"testing"
	"time"
)

func TestBase64URLRoundTrip(t *testing.T) {
	cases := [][]byte{
		[]byte("hello"),
		{0, 1, 2, 3, 255, 254, 253},
		[]byte("cmsai.update.manifest/1"),
	}
	for _, b := range cases {
		enc := Base64URLEncode(b)
		got, ok := Base64URLDecode(enc)
		if !ok {
			t.Fatalf("decode %q: not ok", enc)
		}
		if string(got) != string(b) {
			t.Fatalf("roundtrip mismatch: %q vs %q", got, b)
		}
	}
}

func TestBase64URLDecodeRejectsStandardAlphabet(t *testing.T) {
	for _, s := range []string{"a+b/", "a b", "=", "a===", "a"} {
		if _, ok := Base64URLDecode(s); ok {
			t.Fatalf("expected reject of %q", s)
		}
	}
}

func TestParseTimestampStrict(t *testing.T) {
	good := "2026-01-02T03:04:05Z"
	if _, ok := ParseTimestamp(good); !ok {
		t.Fatalf("expected parse of %q", good)
	}
	for _, bad := range []string{
		"2026-01-02T03:04:05",       // no Z
		"2026-01-02 03:04:05",       // space
		"2026-01-02T03:04:05+00:00", // offset
		"not a time",
		"2026-13-99T99:99:99Z",
	} {
		if _, ok := ParseTimestamp(bad); ok {
			t.Fatalf("expected reject of %q", bad)
		}
	}
}

func TestKeyIDFromPublicKeyPEM(t *testing.T) {
	m := material(t)
	id, ok := KeyIDFromPublicKeyPEM(m.manifestPEM)
	if !ok {
		t.Fatalf("expected key id")
	}
	if len(id) != 64 || !sha256Re.MatchString(id) {
		t.Fatalf("unexpected key id %q", id)
	}
	if id != m.manifestID {
		t.Fatalf("key id mismatch: %q vs %q", id, m.manifestID)
	}
	// A non-RSA / malformed PEM must be rejected.
	if _, ok := KeyIDFromPublicKeyPEM("not a pem"); ok {
		t.Fatalf("expected reject of garbage PEM")
	}
}

func TestParseRSAPublicKeyPEMAndVerify(t *testing.T) {
	m := material(t)
	pub, ok := ParseRSAPublicKeyPEM(m.manifestPEM)
	if !ok {
		t.Fatalf("expected parse")
	}
	msg := []byte("signed bytes")
	sig := signRS256(t, m.manifestKey, msg)
	if !verifyRS256(msg, sig, pub) {
		t.Fatalf("expected valid signature")
	}
	if verifyRS256([]byte("tampered"), sig, pub) {
		t.Fatalf("expected tampered message to fail")
	}
}

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.1", "1.0.0", 1},
		{"1.0.0", "1.0.1", -1},
		{"1.10.0", "1.9.0", 1},
		{"1.0.0-beta", "1.0.0", -1},
		{"1.0.0", "1.0.0-beta", 1},
		{"1.0.0-beta", "1.0.0-alpha", 1},
		{"2.0.0", "1.9.9", 1},
		{"1.2", "1.2.0", 0},
	}
	for _, c := range cases {
		if got := compareVersion(c.a, c.b); got != c.want {
			t.Errorf("compareVersion(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestFormatDBTimeRoundTrip(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s := formatDBTime(now)
	got := parseDBTime(s)
	if !got.Equal(now) {
		t.Fatalf("roundtrip mismatch: %v vs %v", got, now)
	}
	if parseDBTime("").IsZero() == false {
		t.Fatalf("empty should parse to zero time")
	}
}
