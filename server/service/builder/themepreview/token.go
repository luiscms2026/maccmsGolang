package themepreview

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Preview-token wire format (v11 app/common/service/themedesign/ThemePreviewToken.php):
// "exp.theme.sig" where sig is the first 32 hex chars of
// HMAC-SHA256("exp.theme", secret). TTL defaults to 7200s and is clamped to
// [300, 86400]; theme is sanitized to [A-Za-z0-9_-] before signing (v10
// issueToken:21 / verifyToken:53). exp < now is expired; exp == now is not.
const (
	// DefaultTTL is v11 ThemePreviewToken::DEFAULT_TTL.
	DefaultTTL = 7200
	// MinTTL is v11 ThemePreviewToken::MIN_TTL.
	MinTTL = 300
	// MaxTTL is v11 ThemePreviewToken::MAX_TTL.
	MaxTTL = 86400
)

// cleanTheme strips every byte outside [A-Za-z0-9_-] (v11
// ThemePreviewToken::cleanTheme, a byte-wise preg_replace without the /u flag).
func cleanTheme(theme string) string {
	var b strings.Builder
	b.Grow(len(theme))
	for i := 0; i < len(theme); i++ {
		c := theme[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '-':
			b.WriteByte(c)
		}
	}
	return b.String()
}

// payload is v11 ThemePreviewToken::payload: "<exp>.<theme>".
func payload(exp int64, theme string) string {
	return strconv.FormatInt(exp, 10) + "." + theme
}

// signature is v11 ThemePreviewToken::signature: the first 32 hex chars of
// HMAC-SHA256("<exp>.<theme>", secret).
func signature(exp int64, theme, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(payload(exp, theme)))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// issueToken mints a preview token for theme, returning the token, its expiry
// epoch second and whether the theme survived sanitization (v11
// ThemePreviewToken::issue). ttl is clamped to [MinTTL, MaxTTL].
func issueToken(theme, secret string, now, ttl int64) (string, int64, bool) {
	theme = cleanTheme(theme)
	if theme == "" {
		return "", 0, false
	}
	t := clampTTL(ttl)
	exp := now + t
	return payload(exp, theme) + "." + signature(exp, theme, secret), exp, true
}

// verifyToken reports whether token is a valid, unexpired preview token bound to
// expectedTheme (v11 ThemePreviewToken::verify). An empty token, an empty
// secret, a malformed token, an expired exp, a non-matching theme or a bad
// signature all return false. expectedTheme == "" skips the dir-match check
// (v11 treats a null/empty expected theme the same way); callers still gate the
// dir with a name validation before use.
func verifyToken(token, expectedTheme, secret string, now int64) bool {
	token = strings.TrimSpace(token)
	if token == "" || secret == "" {
		return false
	}
	// explode('.', token, 3) with limit 3: at most three parts; a token with
	// more dots puts the trailing dots inside sig, which then fails the len-32
	// check below — same net rejection as v11.
	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 {
		return false
	}
	expStr, rawTheme, sig := parts[0], parts[1], parts[2]
	theme := cleanTheme(rawTheme)

	// ctype_digit(exp) && (int)exp >= now.
	if !isAllDigits(expStr) {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || exp < now {
		return false
	}
	if theme == "" || len(sig) != 32 {
		return false
	}
	if expectedTheme != "" {
		if want := cleanTheme(expectedTheme); want != "" && theme != want {
			return false
		}
	}
	return hmac.Equal([]byte(signature(exp, theme, secret)), []byte(sig))
}

// clampTTL clamps ttl to [MinTTL, MaxTTL] (v11 ThemePreviewToken::issue).
func clampTTL(ttl int64) int64 {
	if ttl < MinTTL {
		return MinTTL
	}
	if ttl > MaxTTL {
		return MaxTTL
	}
	return ttl
}

// isAllDigits reports whether s is non-empty and every byte is an ASCII digit
// (v11 ctype_digit).
func isAllDigits(s string) bool {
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
