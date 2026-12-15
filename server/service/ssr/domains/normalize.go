package domains

import (
	"regexp"
	"strings"

	"golang.org/x/net/idna"
)

// maxDomainLength is the RFC 1035 total-length ceiling (253 characters) that
// v11 DomainNormalizer::normalize() enforces after punycode conversion.
const maxDomainLength = 253

// phpTrimChars is PHP trim()'s default character mask `" \t\n\r\0\x0B"`. It is
// deliberately narrower than strings.TrimSpace (which also strips \f, U+0085
// and U+00A0): v11 normalizes with the default trim(), so a host carrying a
// trailing \f is not silently "cleaned" here — it is left in place and then
// rejected by the label whitelist below, exactly like PHP.
const phpTrimChars = " \t\n\r\x00\x0B"

// domainLabelPattern is v11's LABEL_PATTERN: each dot-separated label is
// 1–63 characters of [a-z0-9-], must start and end with [a-z0-9] (no leading
// or trailing hyphen), and hyphens may only appear in the middle.
var domainLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Normalize mirrors v11 app/common/util/DomainNormalizer::normalize(): it turns
// the varied textual forms of one domain (case, a trailing dot, a host:port
// form, an IDN) into the single canonical string used both for whitelist
// lookup and for the `domain` table's unique index.
//
// The steps, in the exact order v11 applies them (order is load-bearing):
//
//  1. trim the PHP default character mask;
//  2. strip the port — only when the last ':' is followed by digits, otherwise
//     the ':' is left in place and rejected by the label whitelist;
//  3. strip all trailing dots;
//  4. lowercase ASCII (PHP strtolower is ASCII-only);
//  5. convert IDN to punycode ASCII via UTS-46 (golang.org/x/net/idna's
//     Lookup profile, the Go equivalent of idn_to_ascii(..., UTS46));
//  6. validate the RFC 1035 label grammar and the 253-byte total length.
//
// ok is false for any illegal input. The result, when ok, is always lowercase
// ASCII — never the raw input and never an uppercase or IDN form — so it is
// safe to use as a whitelist lookup key.
func Normalize(raw string) (string, bool) {
	host := strings.Trim(raw, phpTrimChars)
	if host == "" {
		return "", false
	}

	// Strip the port only when the last colon is followed by a non-empty run of
	// digits (PHP ctype_digit("") is false, so "example.com:" is left intact
	// and later rejected).
	if i := strings.LastIndexByte(host, ':'); i >= 0 && i+1 < len(host) && allDigits(host[i+1:]) {
		host = host[:i]
	}

	host = strings.TrimRight(host, ".")
	if host == "" {
		return "", false
	}

	host = asciiLower(host)

	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil || ascii == "" {
		return "", false
	}

	if len(ascii) > maxDomainLength {
		return "", false
	}
	for _, label := range strings.Split(ascii, ".") {
		if !domainLabelPattern.MatchString(label) {
			return "", false
		}
	}
	return ascii, true
}

// asciiLower lowercases only A–Z, mirroring PHP strtolower() on a UTF-8 byte
// string (which is byte-oriented and does not fold non-ASCII code points). The
// subsequent idna.ToASCII step is what folds non-ASCII case via UTS-46.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit,
// mirroring PHP ctype_digit().
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
