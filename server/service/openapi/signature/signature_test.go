package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

const emptyBodyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func TestCanonicalizeQuery(t *testing.T) {
	svc := New()
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty returns empty", "", ""},
		{"sorted by key then value, order independent", "b=2&a=1", "a=1&b=2"},
		{"already sorted", "a=1&b=2", "a=1&b=2"},
		{"no equals means empty value", "flag", "flag="},
		{"trailing equals means empty value", "flag=", "flag="},
		{"empty segments dropped", "a=1&&b=2&", "a=1&b=2"},
		{"array params kept and encoded", "a[]=1&a[]=2", "a%5B%5D=1&a%5B%5D=2"},
		{"duplicate tuples not deduped", "a=1&a=1", "a=1&a=1"},
		{"percent case normalized to uppercase", "a=%2b", "a=%2B"},
		{"percent case normalized from uppercase", "a=%2B", "a=%2B"},
		{"literal plus is not a space", "a=+", "a=%2B"},
		{"utf8 percent unchanged", "name=%E5%9B%BE%E7%89%87", "name=%E5%9B%BE%E7%89%87"},
		{"digit keys sort by byte order", "9=b&10=a", "10=a&9=b"},
		{"tilde is unreserved, kept literal", "a=foo~bar", "a=foo~bar"},
		{"tilde percent-encoded decodes and stays literal", "a=" + "%7E", "a=~"},
		{"duplicate keys preserve value order", "b=2&a=1&a=3", "a=1&a=3&b=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := svc.CanonicalizeQuery(tt.in); got != tt.want {
				t.Fatalf("CanonicalizeQuery(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	if svc.CanonicalizeQuery("a=1&b=2") == svc.CanonicalizeQuery("a=1&b=999") {
		t.Fatal("changing a value must change the canonical form")
	}
}

func TestBuildStringToSign(t *testing.T) {
	svc := New()
	got := svc.BuildStringToSign("GET", "/openapi/v1/ping", "", emptyBodyHash, "1758300000", "abc")
	want := "GET\n/openapi/v1/ping\n\n" + emptyBodyHash + "\n1758300000\nabc"
	if got != want {
		t.Fatalf("BuildStringToSign() = %q, want %q", got, want)
	}
}

func TestVerify(t *testing.T) {
	svc := New()
	sts := svc.BuildStringToSign("GET", "/openapi/v1/ping", "", emptyBodyHash, "1758300000", "abc")

	// Cross-check against crypto/hmac so Verify is proven to compute the
	// standard HMAC-SHA256 rather than matching any hard-coded literal.
	mac := hmac.New(sha256.New, []byte("secret-x"))
	mac.Write([]byte(sts))
	expected := hex.EncodeToString(mac.Sum(nil))

	if !svc.Verify("secret-x", sts, expected) {
		t.Fatal("Verify() rejected a correct signature")
	}
	if svc.Verify("secret-y", sts, expected) {
		t.Fatal("Verify() accepted a signature from the wrong secret")
	}
	if svc.Verify("secret-x", sts+"tail", expected) {
		t.Fatal("Verify() accepted a signature over a tampered string-to-sign")
	}
	if svc.Verify("secret-x", sts, expected[:len(expected)-1]+string(flipHex(expected[len(expected)-1]))) {
		t.Fatal("Verify() accepted a tampered signature")
	}
	if svc.Verify("secret-x", sts, "deadbeef") {
		t.Fatal("Verify() accepted a wrong-length signature")
	}
	// Uppercase hex is not normalized: a valid signature with one nibble
	// uppercased must be rejected.
	if svc.Verify("secret-x", sts, strings.ToUpper(expected)) {
		t.Fatal("Verify() accepted an uppercase-hex signature")
	}
}

func flipHex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		if c == '0' {
			return '1'
		}
		return '0'
	case c >= 'a' && c <= 'f':
		if c == 'a' {
			return 'b'
		}
		return 'a'
	default:
		return c
	}
}

// TestFixedVectors locks the spec's independently hard-coded vectors (A–E from
// docs/contracts/open-api.md「固定测试向量」). They are byte-for-byte literals,
// not copied from running this implementation, so an accidental behavior change
// fails here first.
func TestFixedVectors(t *testing.T) {
	svc := New()
	tests := []struct {
		name      string
		method    string
		path      string
		rawQuery  string
		canonical string
		body      string
		bodyHash  string
		secret    string
		ts        string
		nonce     string
		signature string
	}{
		{
			name: "A GET no query no body", method: "GET", path: "/openapi/v1/ping",
			canonical: "", bodyHash: emptyBodyHash,
			secret: "vector-secret-0001", ts: "1758300000", nonce: "vector-nonce-0001",
			signature: "0fc30182c3f83d94d1950038026278692bf9ea6ebdb2dcd704802117427edd17",
		},
		{
			name: "B GET unordered query", method: "GET", path: "/openapi/v1/content",
			rawQuery: "type=vod&page=2", canonical: "page=2&type=vod", bodyHash: emptyBodyHash,
			secret: "vector-secret-0002", ts: "1758300100", nonce: "vector-nonce-0002",
			signature: "3cf5ac4457929b634d7673732bbdc9c15878e12b6b20ab6163e31a45b095e4d4",
		},
		{
			name: "C POST json body", method: "POST", path: "/openapi/v1/ingest",
			body:     `{"title":"hello","views":1}`,
			bodyHash: "f0d0900017c5f7b3ab934bbe0e80d9a1d857aad17292f3e1ac99173cb90064fa",
			secret:   "vector-secret-0003", ts: "1758300200", nonce: "vector-nonce-0003",
			signature: "a0fb6481cad044c303a923c242d2d3c43625c8f0bfa12711b55893f220ffb71a",
		},
		{
			name: "D POST real ingest path", method: "POST", path: "/openapi/v1/ingest/vod",
			rawQuery: "b=2&a=1&a=3", canonical: "a=1&a=3&b=2",
			body:     `{"items":[{"type_id":1,"vod_name":"示例影片"}]}`,
			bodyHash: "0bfe9bd1fe2aff6f85645a3f258d7011167bfa3c0f564d1fb0282a1a8efaead0",
			secret:   "test_secret_do_not_use", ts: "1758400000", nonce: "fixed-nonce-000001",
			signature: "5a15d6e2f0115cc64a2ffc6907ee7d2c74b643a8262e06c9d4747e699d603131",
		},
		{
			name: "E GET real ping path", method: "GET", path: "/openapi/v1/ping",
			canonical: "", bodyHash: emptyBodyHash,
			secret: "test_secret_do_not_use", ts: "1758400000", nonce: "fixed-nonce-000002",
			signature: "024afcc198f7bb9fe877227bb7983bef7589b086e126a5017548807abe2fb412",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			canonical := svc.CanonicalizeQuery(tt.rawQuery)
			if canonical != tt.canonical {
				t.Fatalf("CanonicalizeQuery(%q) = %q, want %q", tt.rawQuery, canonical, tt.canonical)
			}
			if tt.body != "" {
				sum := sha256.Sum256([]byte(tt.body))
				if got := hex.EncodeToString(sum[:]); got != tt.bodyHash {
					t.Fatalf("body hash = %q, want %q", got, tt.bodyHash)
				}
			}
			sts := svc.BuildStringToSign(tt.method, tt.path, canonical, tt.bodyHash, tt.ts, tt.nonce)
			if !svc.Verify(tt.secret, sts, tt.signature) {
				t.Fatalf("Verify() rejected fixed vector %s (sts=%q)", tt.name, sts)
			}
		})
	}
}

// TestVerifyUsesConstantTimeComparison is a source-level guard (mirroring the
// PHP defensive test): the Verify method must literally use the constant-time
// hmac.Equal / subtle.ConstantTimeCompare, never == or bytes.Equal. Timing
// tests are too flaky under CI, so this pins the idiom at the source level and
// accepts the documented limitation that it cannot stop a deliberately
// obfuscated bypass.
func TestVerifyUsesConstantTimeComparison(t *testing.T) {
	src, err := os.ReadFile("signature.go")
	if err != nil {
		t.Fatalf("read signature.go: %v", err)
	}
	body := extractMethodBody(string(src), "Verify")
	if body == "" {
		t.Fatal("could not extract Verify method body from signature.go")
	}
	if !strings.Contains(body, "hmac.Equal(") && !strings.Contains(body, "subtle.ConstantTimeCompare") {
		t.Fatalf("Verify body must use hmac.Equal/subtle.ConstantTimeCompare, got:\n%s", body)
	}
	if strings.Contains(body, "bytes.Equal(") {
		t.Fatalf("Verify body must not use bytes.Equal (not constant-time):\n%s", body)
	}
}

// extractMethodBody returns the source text of the first method with the given
// name by tracking brace depth from the receiver's opening brace.
func extractMethodBody(src, name string) string {
	idx := strings.Index(src, "func (s *OpenApiSignatureService) "+name+"(")
	if idx < 0 {
		return ""
	}
	open := strings.IndexByte(src[idx:], '{')
	if open < 0 {
		return ""
	}
	start := idx + open + 1
	depth := 1
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[start:i]
			}
		}
	}
	return ""
}
