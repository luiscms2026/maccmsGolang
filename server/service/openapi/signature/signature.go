// Package signature implements the pure-computation half of the D17 OpenAPI
// signature authentication (v11 取舍 1): query-string canonicalization,
// string-to-sign assembly and HMAC-SHA256 verification with a constant-time
// comparison. It is the pre-requisite for the auth middleware and, per the
// spec (17-open.md §A2/§F/§G2), has no external dependencies: no HTTP request
// object, no database, no Valkey, no config.
//
// It mirrors v11 OpenApiSignatureService
// (app/common/service/openapi/OpenApiSignatureService.php). The six-field
// string-to-sign is
//
//	StringToSign = METHOD "\n" PATH "\n" CanonicalQuery "\n" BodyHashHex "\n" Timestamp "\n" Nonce
//
// Query canonicalization, body hashing and signing are specified in
// docs/contracts/open-api.md「签名鉴权」. The fixed test vectors A–E in that
// document and in this package's test file are independently hard-coded, so
// any accidental drift in this port breaks the tests first.
//
// The single "\n" join between six fields has a theoretical function-level
// collision, but it is safe under standard HTTP transport because none of the
// six fields can carry a bare newline (see the implicit-assumption note in the
// PHP source). If this scheme is ever reused over a non-HTTP channel, that
// assumption must be re-evaluated.
package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// OpenApiSignatureService is the stateless signature computation. A single
// instance may be shared across goroutines.
type OpenApiSignatureService struct{}

// New returns an OpenApiSignatureService.
func New() *OpenApiSignatureService { return &OpenApiSignatureService{} }

// CanonicalizeQuery normalizes a raw query string (the bytes after "?" and
// before "#", without the "?" itself) so that two spellings that decode to the
// same set of (key, value) tuples yield the same string. Rules, exactly as
// v11/docs/contracts/open-api.md「查询串规范化」:
//
//  1. Empty input yields "".
//  2. Split on "&" only (";" is not a separator); empty segments (consecutive
//     "&&", trailing "&") are dropped.
//  3. Each segment splits on its first "=" into key/value; no "=" means an
//     empty value ("flag" == "flag=").
//  4. Key and value are each percent-decoded (RFC 3986; "+" is a literal, not
//     a space) then re-encoded: unreserved bytes (A-Z a-z 0-9 - . _ ~) are
//     emitted as-is, every other byte becomes "%" + two uppercase hex digits.
//  5. Array params ("a[]=1&a[]=2") keep their "["/"]" encoded as %5B/%5D and
//     stay distinct tuples — no dedupe, no merge.
//  6. Tuples sort by key then by value using byte order (not numeric order);
//     equal tuples are kept, not deduped.
//  7. Join with "key=value" separated by "&".
func (s *OpenApiSignatureService) CanonicalizeQuery(raw string) string {
	if raw == "" {
		return ""
	}

	type pair struct{ key, value string }
	pairs := make([]pair, 0, 8)
	for _, segment := range strings.Split(raw, "&") {
		if segment == "" {
			continue
		}
		key, value := segment, ""
		if i := strings.IndexByte(segment, '='); i >= 0 {
			key, value = segment[:i], segment[i+1:]
		}
		pairs = append(pairs, pair{canonicalizeComponent(key), canonicalizeComponent(value)})
	}
	if len(pairs) == 0 {
		return ""
	}

	// Go's string "<" is byte-wise lexicographic, matching PHP strcmp (not the
	// numeric comparison PHP's "<=>" applies to digit-only strings). This is
	// the defensive single line that keeps "10" < "9".
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].value < pairs[j].value
	})

	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(p.key)
		b.WriteByte('=')
		b.WriteString(p.value)
	}
	return b.String()
}

// BuildStringToSign joins the six fields with single "\n" separators in the
// fixed order method/path/canonicalQuery/bodyHash/timestamp/nonce. method is
// the caller's responsibility to uppercase (mirroring v11: this method does
// not re-normalize it).
func (s *OpenApiSignatureService) BuildStringToSign(method, path, canonicalQuery, bodyHash, timestamp, nonce string) string {
	return strings.Join([]string{method, path, canonicalQuery, bodyHash, timestamp, nonce}, "\n")
}

// Verify reports whether providedHex is the HMAC-SHA256 (lowercase hex) of
// stringToSign keyed by secret. The comparison is constant-time — it must be
// hmac.Equal / subtle.ConstantTimeCompare, never == or bytes.Equal — so a
// mismatched prefix does not leak timing information. The provided signature
// must be lowercase hex; no case normalization is applied.
func (s *OpenApiSignatureService) Verify(secret, stringToSign, providedHex string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stringToSign))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(providedHex))
}

// canonicalizeComponent applies the step-4 percent-decode / re-encode of
// CanonicalizeQuery to a single key or value.
func canonicalizeComponent(raw string) string {
	decoded := percentDecode(raw)
	const hexUpper = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(decoded))
	for i := 0; i < len(decoded); i++ {
		c := decoded[i]
		if isUnreserved(c) {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexUpper[c>>4])
			b.WriteByte(hexUpper[c&0x0f])
		}
	}
	return b.String()
}

// percentDecode replicates PHP rawurldecode for byte strings: "%XX" (two hex
// digits) becomes the decoded byte; everything else — including a literal "+",
// which is NOT decoded to a space here — passes through unchanged. Invalid or
// incomplete "%" sequences are left as-is.
func percentDecode(raw string) string {
	if !strings.Contains(raw, "%") {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		if c == '%' && i+2 < len(raw) && isHex(raw[i+1]) && isHex(raw[i+2]) {
			b.WriteByte(unhex(raw[i+1])<<4 | unhex(raw[i+2]))
			i += 3
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == '_' || c == '~'
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}
