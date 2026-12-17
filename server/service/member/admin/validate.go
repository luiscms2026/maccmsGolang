package admin

import (
	"net"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// Field/column length bounds mirroring v11 AdminUserService (mb_strlen, i.e.
// rune counts, not bytes).
const (
	nameMaxLength     = 30
	nickNameMaxLength = 30
	emailMaxLength    = 120
	text255MaxLength  = 255
)

// Password policy bounds mirroring v11 PasswordPolicy: 8-72 bytes (bcrypt
// truncates at 72), with at least one ASCII letter and one ASCII digit.
const (
	passwordMinLen = 8
	passwordMaxLen = 72
)

// phpTrimChars is PHP trim()'s default character list, matching v11's
// `trim($value)` calls (no explicit charlist).
const phpTrimChars = " \t\n\r\x00\x0B"

func trimPHP(s string) string { return strings.Trim(s, phpTrimChars) }

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar: rejects
// ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode line/paragraph
// separators (U+2028/U+2029), and every Cf format char except ZWNJ (U+200C),
// ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// assertGuardedName mirrors v11 AdminUserService::assertGuardedName: a string,
// trimmed, non-empty, at most 30 runes and free of disallowed chars. The login
// `name` shape here is the admin-side rule (looser than the public register
// whitelist, matching v11).
func assertGuardedName(value string) (string, error) {
	s := trimPHP(value)
	if s == "" || runeLen(s) > nameMaxLength || hasDisallowedChar(s) {
		return "", ErrValidation
	}
	return s, nil
}

// assertNickName mirrors v11 AdminUserService::assertNickName: a string,
// trimmed, at most 30 runes and free of disallowed chars. Empty clears the
// field.
func assertNickName(value string) (string, error) {
	s := trimPHP(value)
	if runeLen(s) > nickNameMaxLength || hasDisallowedChar(s) {
		return "", ErrValidation
	}
	return s, nil
}

// assertEmail mirrors v11 AdminUserService::assertEmail: a string, trimmed;
// empty clears the field; otherwise at most 120 runes and structurally valid
// (PHP FILTER_VALIDATE_EMAIL).
func assertEmail(value string) (string, error) {
	s := trimPHP(value)
	if s == "" {
		return "", nil
	}
	if runeLen(s) > emailMaxLength || !validEmailShape(s) {
		return "", ErrValidation
	}
	return s, nil
}

// assertDigits mirrors v11 AdminUserService::assertPattern for the pure-digit
// QQ / phone patterns: a string, trimmed; empty clears the field; otherwise
// exactly minLen..maxLen ASCII digits.
func assertDigits(value string, minLen, maxLen int) (string, error) {
	s := trimPHP(value)
	if s == "" {
		return "", nil
	}
	if len(s) < minLen || len(s) > maxLen {
		return "", ErrValidation
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", ErrValidation
		}
	}
	return s, nil
}

// assertText255 mirrors v11 AdminUserService::assertText255 (portrait/question/
// answer): a string, trimmed, at most 255 runes and free of disallowed chars.
// No format validation (portrait is an arbitrary URL; question/answer are free
// text).
func assertText255(value string) (string, error) {
	s := trimPHP(value)
	if runeLen(s) > text255MaxLength || hasDisallowedChar(s) {
		return "", ErrValidation
	}
	return s, nil
}

// passwordPolicyValid mirrors v11 PasswordPolicy::validate: 8-72 bytes (bcrypt
// truncates at 72), and must contain at least one ASCII letter and one ASCII
// digit. Length is measured in bytes (PHP strlen), not runes.
func passwordPolicyValid(password string) bool {
	if l := len(password); l < passwordMinLen || l > passwordMaxLen {
		return false
	}
	var hasLetter, hasDigit bool
	for i := 0; i < len(password); i++ {
		c := password[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
			hasLetter = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

// bcryptGenerate is the default bcrypt hash (DefaultCost). It is the seam the
// injected PasswordHasher replaces in tests.
func bcryptGenerate(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// validEmailShape mirrors PHP FILTER_VALIDATE_EMAIL (v11
// UserProfileService::assertEmail) closely enough for the admin create path:
//   - exactly one '@' and an ASCII local part of 1..64 bytes split into
//     non-empty dot-separated atoms drawn from the RFC atext set;
//   - either a hostname with >=2 labels, each 1..63 ASCII alnum/hyphen bytes
//     starting and ending alphanumeric, with the final label starting with an
//     ASCII letter (PHP rejects all-numeric TLDs);
//   - or a bracketed IPv4 literal / "IPv6:" literal (case-insensitive prefix)
//     accepted by net.ParseIP.
//
// Non-ASCII bytes are rejected: PHP's validator does not accept IDN raw UTF-8.
func validEmailShape(email string) bool {
	if email == "" || strings.Count(email, "@") != 1 {
		return false
	}
	at := strings.IndexByte(email, '@')
	local, domain := email[:at], email[at+1:]
	if len(local) == 0 || len(local) > 64 || domain == "" || len(domain) > 255 {
		return false
	}
	for _, label := range strings.Split(local, ".") {
		if label == "" {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if isASCIIAlnum(c) || strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0 {
				continue
			}
			return false
		}
	}

	if domain[0] == '[' {
		if domain[len(domain)-1] != ']' {
			return false
		}
		return validDomainLiteral(domain[1 : len(domain)-1])
	}

	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) < 1 || len(label) > 63 {
			return false
		}
		if !isASCIIAlnum(label[0]) || !isASCIIAlnum(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if isASCIIAlnum(c) || c == '-' {
				continue
			}
			return false
		}
	}
	last := labels[len(labels)-1]
	if !((last[0] >= 'a' && last[0] <= 'z') || (last[0] >= 'A' && last[0] <= 'Z')) {
		return false
	}
	return true
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func validDomainLiteral(inner string) bool {
	if inner == "" {
		return false
	}
	if len(inner) >= 5 && strings.EqualFold(inner[:5], "ipv6:") {
		rest := inner[5:]
		if !strings.Contains(rest, ":") {
			return false
		}
		return net.ParseIP(rest) != nil
	}
	return validIPv4Literal(inner)
}

func validIPv4Literal(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, part := range parts {
		if len(part) == 0 || len(part) > 3 {
			return false
		}
		if len(part) > 1 && part[0] == '0' {
			return false
		}
		n := 0
		for i := 0; i < len(part); i++ {
			c := part[i]
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		if n > 255 {
			return false
		}
	}
	return true
}
