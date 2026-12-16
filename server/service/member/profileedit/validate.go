package profileedit

import (
	"net"
	"strings"
	"unicode"
	"unicode/utf8"
)

// phpTrimChars is PHP trim()'s default character list, matching v11's
// `trim($value)` calls (no explicit charlist). It deliberately excludes
// Unicode whitespace, so e.g. U+3000 is preserved rather than stripped.
const phpTrimChars = " \t\n\r\x00\x0B"

// trimPHP is PHP trim()'s default behaviour.
func trimPHP(s string) string { return strings.Trim(s, phpTrimChars) }

// runeLen is utf8.RuneCountInString, aliased for mb_strlen semantics.
func runeLen(s string) int { return utf8.RuneCountInString(s) }

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields (nickname, security question/answer): ASCII control chars
// (0x00-0x1F) and DEL (0x7F), Unicode line/paragraph separators U+2028/U+2029,
// and every Unicode Cf format character except ZWNJ (U+200C), ZWJ (U+200D)
// and soft hyphen (U+00AD).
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

// assertNickName mirrors v11 UserProfileService::assertNickName: a string,
// trimmed, at most NickNameMaxLength runes and free of disallowed chars. An
// empty string is allowed (clears the field).
func assertNickName(value any) (string, error) {
	s, ok := value.(string)
	if !ok {
		return "", ErrValidationFailed
	}
	s = trimPHP(s)
	if runeLen(s) > NickNameMaxLength || hasDisallowedChar(s) {
		return "", ErrValidationFailed
	}
	return s, nil
}

// assertEmail mirrors v11 UserProfileService::assertEmail: a string, trimmed;
// empty clears the field; otherwise at most EmailMaxLength runes and a
// structurally valid address (PHP FILTER_VALIDATE_EMAIL).
func assertEmail(value any) (string, error) {
	s, ok := value.(string)
	if !ok {
		return "", ErrValidationFailed
	}
	s = trimPHP(s)
	if s == "" {
		return "", nil
	}
	if runeLen(s) > EmailMaxLength || !validEmailShape(s) {
		return "", ErrValidationFailed
	}
	return s, nil
}

// assertDigits mirrors v11 UserProfileService::assertPattern for the
// pure-digit QQ / phone patterns: a string, trimmed; empty clears the field;
// otherwise exactly minLen..maxLen ASCII digits.
func assertDigits(value any, minLen, maxLen int) (string, error) {
	s, ok := value.(string)
	if !ok {
		return "", ErrValidationFailed
	}
	s = trimPHP(s)
	if s == "" {
		return "", nil
	}
	if len(s) < minLen || len(s) > maxLen {
		return "", ErrValidationFailed
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", ErrValidationFailed
		}
	}
	return s, nil
}

// assertSecurityText mirrors v11 UserProfileService::assertSecurityText: a
// string, trimmed, non-empty, at most SecurityQAMaxLength runes and free of
// disallowed chars.
func assertSecurityText(value any) (string, error) {
	s, ok := value.(string)
	if !ok {
		return "", ErrValidationFailed
	}
	s = trimPHP(s)
	if s == "" || runeLen(s) > SecurityQAMaxLength || hasDisallowedChar(s) {
		return "", ErrValidationFailed
	}
	return s, nil
}

// validEmailShape mirrors PHP FILTER_VALIDATE_EMAIL (v11
// UserProfileService::assertEmail) closely enough for the profile path:
//   - exactly one '@' and an ASCII local part of 1..64 bytes split into
//     non-empty dot-separated atoms drawn from the RFC atext set;
//   - either a hostname with >=2 labels, each 1..63 ASCII alnum/hyphen bytes
//     starting and ending alphanumeric, with the final label starting with an
//     ASCII letter (PHP rejects all-numeric TLDs such as "a@1.2"/"a@a.123");
//   - or a bracketed IPv4 literal / "IPv6:" literal (case-insensitive prefix)
//     accepted by net.ParseIP, matching PHP's domain-literal branches.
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
