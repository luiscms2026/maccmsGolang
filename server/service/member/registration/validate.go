package registration

import (
	"strings"
	"unicode/utf8"
)

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"

// trimPHP mirrors PHP trim()'s default character list.
func trimPHP(s string) string { return strings.Trim(s, phpTrimChars) }

// nameRuneAllowed reports whether r is in the v11 name whitelist
// [A-Za-z0-9_\x{4e00}-\x{9fa5}-]. The whitelist is explicit ASCII ranges plus
// the CJK block U+4E00-U+9FA5 — never \w, so fullwidth ASCII, Cyrillic and
// other look-alike scripts are rejected (v11 P1 note at Auth.php:57).
func nameRuneAllowed(r rune) bool {
	switch {
	case r >= 'A' && r <= 'Z':
		return true
	case r >= 'a' && r <= 'z':
		return true
	case r >= '0' && r <= '9':
		return true
	case r == '_' || r == '-':
		return true
	case r >= 0x4e00 && r <= 0x9fa5:
		return true
	default:
		return false
	}
}

// normalizeName mirrors Auth::register's controller rule
// (`require|string|length:3,30|regex:/^[A-Za-z0-9_\x{4e00}-\x{9fa5}-]+$/u`,
// app/api/controller/Auth.php:77) followed by UserAuthService::register's
// service-side trim (`$normalizedName = trim($name)`).
//
// The controller validates the raw request value, so leading/trailing spaces
// and tabs are rejected rather than silently trimmed (v11 only accepts the
// whitelisted characters). Length is measured on the raw value in runes
// (ThinkPHP `length` uses mb_strlen). PCRE `$` without `/D` accepts one final
// LF before end-of-subject, so "alice01\n" passes the controller regex and is
// then trimmed by the service. On success this returns the PHP-trimmed name;
// on failure it returns ErrValidationFailed.
func normalizeName(name string) (string, error) {
	if name == "" {
		return "", ErrValidationFailed
	}
	if rl := utf8.RuneCountInString(name); rl < NameMinLen || rl > NameMaxLen {
		return "", ErrValidationFailed
	}
	check := name
	if strings.HasSuffix(check, "\n") {
		check = check[:len(check)-1]
	}
	if check == "" {
		return "", ErrValidationFailed
	}
	for _, r := range check {
		if !nameRuneAllowed(r) {
			return "", ErrValidationFailed
		}
	}
	n := trimPHP(name)
	if n == "" {
		return "", ErrValidationFailed
	}
	return n, nil
}

// validateControllerFields mirrors the remaining controller-level field rules
// in Auth::register (`app/api/controller/Auth.php:77`): password is required
// (an absent/empty value is a generic validation_failed before the service
// switch runs), while optional string fields have the same rune caps as
// user.phone(20)/user.email(120) and the captcha/code columns. These run on
// the raw request values before the registration switch, matching ThinkPHP
// Validate running before UserAuthService::register.
func validateControllerFields(req Request) error {
	if req.Password == "" {
		return ErrValidationFailed
	}
	if utf8.RuneCountInString(req.CaptchaID) > 64 ||
		utf8.RuneCountInString(req.CaptchaCode) > 20 ||
		utf8.RuneCountInString(req.Phone) > 20 ||
		utf8.RuneCountInString(req.SmsCode) > 20 ||
		utf8.RuneCountInString(req.Email) > 120 ||
		utf8.RuneCountInString(req.MailCode) > 20 {
		return ErrValidationFailed
	}
	return nil
}

// passwordPolicyValid mirrors v11 PasswordPolicy::validate
// (app/common/util/PasswordPolicy.php): 8-72 bytes (bcrypt truncates at 72),
// and must contain at least one ASCII letter and one ASCII digit. Length is
// measured in bytes (PHP strlen), not runes.
func passwordPolicyValid(password string) bool {
	if l := len(password); l < PasswordMinLen || l > PasswordMaxLen {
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

// isUsernameFiltered mirrors v11 UserAuthService::isUsernameFiltered: a
// case-insensitive substring match against any configured word. Empty words
// (after trimming) are skipped so a stray blank config entry never rejects
// every name. ASCII case-folding approximates mb_stripos; for the CJK filter
// words the match is a plain substring either way.
func isUsernameFiltered(name string, words []string) bool {
	lower := strings.ToLower(name)
	for _, w := range words {
		w = trimPHP(w)
		if w == "" {
			continue
		}
		if strings.Contains(lower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// extractEmailHost mirrors v11 EmailHostPolicy::extractHost: everything after
// the first '@' (explode('@', $email, 2)); empty string when there is no '@'.
func extractEmailHost(email string) string {
	if i := strings.IndexByte(email, '@'); i >= 0 {
		return email[i+1:]
	}
	return ""
}

// emailHostAllowed mirrors v11 EmailHostPolicy::assertAllowed: when the white
// list is non-empty the host must appear in it (exact, case-sensitive); the
// black list then rejects independently (exact, case-sensitive). Empty lists
// pass. Matching is deliberately case-sensitive, preserving v10's
// byte-for-byte behaviour.
func emailHostAllowed(email string, white, black []string) bool {
	host := extractEmailHost(email)

	if len(white) > 0 && !containsString(white, host) {
		return false
	}
	if containsString(black, host) {
		return false
	}
	return true
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
