package audit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestShouldLog(t *testing.T) {
	cases := map[string]bool{
		"POST":    true,
		"put":     true,
		"patch":   true,
		"DELETE":  true,
		"GET":     false,
		"HEAD":    false,
		"OPTIONS": false,
		"":        false,
	}
	for method, want := range cases {
		if got := ShouldLog(method); got != want {
			t.Errorf("ShouldLog(%q) = %v, want %v", method, got, want)
		}
	}
}

func TestMaskSensitiveAndSafeAndUnknown(t *testing.T) {
	got := Mask(map[string]any{
		"name":          "ok-name",
		"password":      "super-secret-plaintext",
		"secret":        "another-secret",
		"unknown_probe": "should-not-appear",
		"page":          float64(2),
		"enabled":       true,
		"nested":        map[string]any{"password": "x"},
		"name_as_array": []any{"a", "b"},
	}, nil)

	if got["name"] != "ok-name" {
		t.Errorf("name = %q, want ok-name", got["name"])
	}
	if got["password"] != SecretMask {
		t.Errorf("password = %q, want %q", got["password"], SecretMask)
	}
	if got["secret"] != SecretMask {
		t.Errorf("secret = %q, want %q", got["secret"], SecretMask)
	}
	if got["unknown_probe"] != Omitted {
		t.Errorf("unknown_probe = %q, want %q", got["unknown_probe"], Omitted)
	}
	if got["page"] != "2" {
		t.Errorf("page = %q, want 2", got["page"])
	}
	if got["enabled"] != "1" {
		t.Errorf("enabled = %q, want 1", got["enabled"])
	}
	if got["nested"] != Omitted {
		t.Errorf("nested = %q, want %q", got["nested"], Omitted)
	}
	if got["name_as_array"] != Omitted {
		t.Errorf("name_as_array = %q, want %q", got["name_as_array"], Omitted)
	}
	for _, v := range got {
		if v == "super-secret-plaintext" || v == "another-secret" || v == "should-not-appear" {
			t.Fatalf("sensitive plaintext leaked into summary: %+v", got)
		}
	}
}

func TestMaskExtraRedactOverridesSafeField(t *testing.T) {
	got := Mask(map[string]any{"lang": "ja"}, []string{"lan"})
	if got["lang"] != SecretMask {
		t.Errorf("lang = %q, want %q (extra fragment 'lan' must override safe field)", got["lang"], SecretMask)
	}

	got = Mask(map[string]any{"lang": "en"}, nil)
	if got["lang"] != "en" {
		t.Errorf("lang = %q, want en (no extra fragment)", got["lang"])
	}
}

func TestMaskTruncatesLongValue(t *testing.T) {
	long := strings.Repeat("a", 250)
	got := Mask(map[string]any{"name": long}, nil)
	want := strings.Repeat("a", 200) + "..."
	if got["name"] != want {
		t.Fatalf("name truncation = %d runes, want 203 runes (200 + suffix)", len([]rune(got["name"])))
	}
}

func TestMaskURI(t *testing.T) {
	got := MaskURI("http://x/admin/vods?page=1&password=abc&token=tok&mid=2&name=ok", nil)
	for _, plain := range []string{"password=abc", "token=tok"} {
		if strings.Contains(got, plain) {
			t.Errorf("MaskURI leaked %q in %q", plain, got)
		}
	}
	for _, keep := range []string{"page=1", "mid=2", "name=ok"} {
		if !strings.Contains(got, keep) {
			t.Errorf("MaskURI over-masked safe params: %q", got)
		}
	}
	if !strings.Contains(got, "password=%2A%2A%2A%2A%2A%2A%2A%2A") {
		t.Errorf("MaskURI did not replace secret value with encoded mask: %q", got)
	}
}

func TestMaskURIWithExtraRedactAndArrayKey(t *testing.T) {
	// Array-style key `foo[lang]` is judged by the name before the bracket
	// (`foo`), so an extra fragment "lang" does NOT match it (v11 maskUri).
	got := MaskURI("/x?foo[lang]=ja&bar=1", []string{"lang"})
	if !strings.Contains(got, "foo[lang]=ja") {
		t.Errorf("MaskURI should keep non-matching bracket base: %q", got)
	}

	// A bracket key whose base is a secret field IS masked.
	got = MaskURI("/x?token[sub]=abc&bar=1", nil)
	if strings.Contains(got, "token[sub]=abc") {
		t.Errorf("MaskURI leaked secret bracket key: %q", got)
	}
	if !strings.Contains(got, "bar=1") {
		t.Errorf("MaskURI over-masked: %q", got)
	}
}

func TestExtraRedactParsing(t *testing.T) {
	got := ExtraRedact("foo | LAN,\nbar, Foo  dup")
	want := []string{"foo", "lan", "bar", "dup"}
	if len(got) != len(want) {
		t.Fatalf("ExtraRedact = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ExtraRedact = %v, want %v", got, want)
		}
	}

	// Fragments > 64 bytes are ignored; 64 bytes is kept.
	got = ExtraRedact(strings.Repeat("x", 65) + "," + strings.Repeat("y", 64))
	if len(got) != 1 || got[0] != strings.Repeat("y", 64) {
		t.Fatalf("ExtraRedact length filtering = %v", got)
	}
}

func TestCryptoRoundTrip(t *testing.T) {
	plain := `{"lang":"zh-Hant","password":"********"}`
	enc := Encrypt(plain, "secret123")
	if !IsEncrypted(enc) {
		t.Fatalf("Encrypt did not produce MACENC1 prefix: %q", enc)
	}
	if enc == plain {
		t.Fatal("Encrypt returned plaintext")
	}

	got, ok := Decrypt(enc, "secret123")
	if !ok || got != plain {
		t.Fatalf("Decrypt = (%q, %v), want (%q, true)", got, ok, plain)
	}

	if _, ok := Decrypt(enc, "other"); ok {
		t.Fatal("Decrypt with wrong secret succeeded")
	}

	if got, ok := Decrypt(`{"a":1}`, "secret123"); !ok || got != `{"a":1}` {
		t.Fatalf("Decrypt(non-encrypted) = (%q, %v)", got, ok)
	}

	if _, ok := Decrypt(CryptoPrefix+"!!!!", "secret123"); ok {
		t.Fatal("Decrypt(corrupted) succeeded")
	}

	if Encrypt("", "secret123") != "" {
		t.Fatal("Encrypt(empty) should return empty")
	}
}

func TestDecodeSummary(t *testing.T) {
	v, undec := decodeSummary(`{"name":"x"}`, "s")
	if undec || v.(map[string]any)["name"] != "x" {
		t.Fatalf("decodeSummary(object) = (%v, %v)", v, undec)
	}

	if v, undec := decodeSummary("null", "s"); v != nil || undec {
		t.Fatalf("decodeSummary(null) = (%v, %v)", v, undec)
	}
	if v, undec := decodeSummary("", "s"); v != nil || undec {
		t.Fatalf("decodeSummary(empty) = (%v, %v)", v, undec)
	}

	enc := Encrypt(`{"lang":"ja"}`, "k")
	stored, _ := json.Marshal(enc)
	v, undec = decodeSummary(string(stored), "k")
	if undec {
		t.Fatal("decodeSummary(encrypted) reported undecryptable")
	}
	m, ok := v.(map[string]any)
	if !ok || m["lang"] != "ja" {
		t.Fatalf("decodeSummary(encrypted) = %v", v)
	}

	if _, undec := decodeSummary(string(stored), "other"); !undec {
		t.Fatal("decodeSummary(encrypted, wrong secret) should be undecryptable")
	}
}
