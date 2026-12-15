package auth

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// LegacyPasswordVerifier mirrors v11 app/common/service/auth/LegacyPasswordVerifier.php
// (issue #526): the single verifier that accepts both bcrypt (password_hash)
// and the four v10 password storage forms carried over by the migration.
//
// Stored forms (user.password):
//
//   - bcrypt etc. password_hash() output — verified with password_verify.
//   - v10 legacy `v10md5$` + 32 hex chars (md5 of the v10 raw value).
//   - a bare 32-hex-char string (libraries migrated before issue #526).
//   - the empty string — always fails.
//
// v10 verification compares md5(candidate) for candidate in
// {raw, f_new(raw), f_old(raw)} where f(r) = htmlspecialchars(urldecode(trim(r))):
// f_new uses the PHP 8.1+ default flags (ENT_QUOTES | ENT_SUBSTITUTE |
// ENT_HTML401), f_old the pre-8.1 flags (ENT_COMPAT | ENT_HTML401). Both are
// tried because the same site's hashes may have been written under different
// PHP eras. Submitting the hash itself is rejected (v10's documented "漏洞 8"):
// the raw value is never compared against the stored hash directly.
//
// Timing: the legacy and empty-string paths both run one extra password_verify
// against a fixed dummy bcrypt hash (result discarded) so their cost matches
// the bcrypt path and the caller's "nonexistent account runs a dummy hash"
// path — the response time must not reveal whether an account's password is
// still a v10 legacy value.
type LegacyPasswordVerifier struct{}

// v10 prefix used by the migration to tag a legacy md5 value.
const legacyPrefix = "v10md5$"

// dummyHash is the fixed fake bcrypt hash used only for timing alignment
// (password_hash() output, cost 10, corresponding plaintext meaningless). It
// is not a secret; it matches v11 LegacyPasswordVerifier::DUMMY_HASH.
const dummyHash = "$2y$10$MBXzUEKwxPs6dxKJybW7oelKTO0tdFYUqucleZjJ2lMP.9sAHMAba"

// Verify reports whether raw authenticates against stored (bcrypt or a v10
// legacy form). It is constant-work across the bcrypt / legacy / empty paths.
func (LegacyPasswordVerifier) Verify(raw, stored string) bool {
	legacy, isLegacy := legacyHex(stored)
	if !isLegacy && stored != "" {
		return bcrypt.CompareHashAndPassword([]byte(stored), []byte(raw)) == nil
	}

	// Timing alignment: the legacy and empty-stored paths run one bcrypt
	// verify against the dummy hash (result discarded), matching the bcrypt
	// path's cost and the caller's nonexistent-account dummy-verify path.
	_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte(raw))

	if !isLegacy || legacy == "" {
		return false
	}

	matched := false
	for _, candidate := range candidates(raw) {
		sum := md5.Sum([]byte(candidate))
		if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(legacy)) == 1 {
			matched = true
		}
	}
	return matched
}

// NeedsRehash reports whether stored is a legacy v10 md5 form that must be
// rewritten to bcrypt after a successful verify (v11
// LegacyPasswordVerifier::needsRehash).
func (LegacyPasswordVerifier) NeedsRehash(stored string) bool {
	_, isLegacy := legacyHex(stored)
	return isLegacy
}

// legacyHex returns (hex, isLegacy). isLegacy is true when stored is a legacy
// md5 form: the lowercase 32-hex value, or "" for a malformed `v10md5$`-tagged
// value (always fails). isLegacy is false for any other form (bcrypt, empty, or
// arbitrary). Mirrors LegacyPasswordVerifier::legacyHex.
func legacyHex(stored string) (string, bool) {
	if strings.HasPrefix(stored, legacyPrefix) {
		h := stored[len(legacyPrefix):]
		if isHex32(h) {
			return strings.ToLower(h), true
		}
		return "", true
	}
	if isHex32(stored) {
		return strings.ToLower(stored), true
	}
	return "", false
}

// isHex32 reports whether s is exactly 32 hex characters ([0-9a-fA-F]{32}).
func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isHexDigit(s[i]) {
			return false
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// candidates mirrors LegacyPasswordVerifier::candidates: the unique, non-empty
// set {raw, f_new(raw), f_old(raw)} in that order, where
// f(r) = htmlspecialchars(urldecode(trim(r))). Empty results (e.g. an all-space
// password or an invalid-UTF-8 input under the old no-substitute flags) are
// dropped, matching PHP array_filter(fn: c !== ”) + array_unique.
func candidates(raw string) []string {
	decoded := phpURLDecode(strings.Trim(raw, phpTrimChars))

	values := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	appendUnique := func(v string) {
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		values = append(values, v)
	}

	appendUnique(raw)
	appendUnique(htmlSpecialChars(decoded, true, true))   // ENT_QUOTES | ENT_SUBSTITUTE
	appendUnique(htmlSpecialChars(decoded, false, false)) // ENT_COMPAT (no substitute)
	return values
}

// htmlSpecialChars mirrors PHP htmlspecialchars for the ENT_HTML401 doc type
// with the default double_encode=true: every & < > " (and, when quotes is
// true, ') is entity-encoded, and an existing entity's & is re-encoded. When
// substitute is true (ENT_SUBSTITUTE) invalid UTF-8 bytes become U+FFFD;
// otherwise (ENT_COMPAT without ENT_SUBSTITUTE/ENT_IGNORE) PHP returns an empty
// string for the whole input when it contains an invalid code unit sequence.
func htmlSpecialChars(s string, quotes, substitute bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			// Invalid UTF-8 byte.
			if substitute {
				b.WriteRune(utf8.RuneError) // U+FFFD
				i++
				continue
			}
			return ""
		}
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			if quotes {
				b.WriteString("&#039;")
			} else {
				b.WriteRune(r)
			}
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// phpURLDecode mirrors PHP urldecode (not rawurldecode): %XX becomes the byte
// and '+' becomes a space; an invalid escape sequence is left verbatim.
func phpURLDecode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '+':
			b.WriteByte(' ')
		case c == '%' && i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2]):
			b.WriteByte(unhex(s[i+1])<<4 | unhex(s[i+2]))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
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
