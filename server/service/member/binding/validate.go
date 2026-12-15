package binding

import (
	"net"
	"strings"
	"unicode/utf8"
)

// phpTrimChars is PHP trim()'s default character list, matching v11 bind()'s
// and sendCode()'s `trim($target)` (no explicit charlist). It deliberately
// excludes Unicode whitespace, so e.g. U+3000 is preserved — exactly as PHP
// trim() would leave it — rather than silently stripped like strings.TrimSpace.
const phpTrimChars = " \t\n\r\x00\x0B"

// ValidateChannel returns ErrValidationFailed unless channel is ChannelPhone or
// ChannelEmail (v11 UserBindService::assertChannel).
func ValidateChannel(channel string) error {
	if channel != ChannelPhone && channel != ChannelEmail {
		return ErrValidationFailed
	}
	return nil
}

// ValidatePhone returns ErrValidationFailed unless phone matches v11
// PHONE_PATTERN `^\d{5,20}$`: 5 to 20 ASCII digits and nothing else.
func ValidatePhone(phone string) error {
	if len(phone) < PhoneMinDigits || len(phone) > PhoneMaxDigits {
		return ErrValidationFailed
	}
	for i := 0; i < len(phone); i++ {
		if phone[i] < '0' || phone[i] > '9' {
			return ErrValidationFailed
		}
	}
	return nil
}

// ValidateEmail returns ErrValidationFailed unless email is non-empty, at most
// EmailMaxLength runes and structurally an email, mirroring v11
// UserBindService::assertEmailFormat (mb_strlen <= 120 and
// FILTER_VALIDATE_EMAIL).
func ValidateEmail(email string) error {
	if email == "" || utf8.RuneCountInString(email) > EmailMaxLength || !validEmailShape(email) {
		return ErrValidationFailed
	}
	return nil
}

// validEmailShape mirrors PHP FILTER_VALIDATE_EMAIL (v11
// UserBindService::assertEmailFormat) closely enough for the binding path:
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

// EmailHostAllowed mirrors v11 EmailHostPolicy::assertAllowed exactly:
//
//   - the host is everything after the FIRST '@' (explode('@', email, 2);
//     no '@' yields ""); case-sensitive;
//   - a non-empty white list requires the host to match one entry exactly
//     (no suffix matching);
//   - independently, any black-list hit rejects;
//   - both empty means allow.
func EmailHostAllowed(email string, whiteHosts, blackHosts []string) bool {
	host := extractHost(email)

	if len(whiteHosts) > 0 && !contains(whiteHosts, host) {
		return false
	}
	if contains(blackHosts, host) {
		return false
	}
	return true
}

// extractHost returns everything after the first '@' of email, or "" when
// there is no '@' (v11 EmailHostPolicy::extractHost, explode('@', email, 2)).
func extractHost(email string) string {
	i := strings.IndexByte(email, '@')
	if i < 0 {
		return ""
	}
	return email[i+1:]
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
