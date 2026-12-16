package website

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// The URL-scheme and format-character guards reproduced locally so this slice
// stays self-contained (no catalog -> vod dependency). They mirror v11
// UrlSchemeGuard::isAllowedScheme and FormatCharGuard::hasDisallowedChar
// (app/common/util/UrlSchemeGuard.php, FormatCharGuard.php); the same logic
// also lives in server/service/vod/sources/guard.go for the vod domain.

// schemeRe is v11 UrlSchemeGuard::SCHEME_PATTERN: a scheme header is an
// ASCII letter followed by letters/digits/+/-/. up to the first colon.
var schemeRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*):`)

// numericCharRefRe matches a decimal or hexadecimal numeric character
// reference with an optional trailing semicolon (v11
// UrlSchemeGuard::decodeNumericCharRefs).
var numericCharRefRe = regexp.MustCompile(`&#(?:([0-9]+)|[xX]([0-9a-fA-F]+))(;?)`)

// urlOrEmptyRe is v11 WebsiteService::URL_OR_EMPTY
// (`/^($|https?:\/\/\S+$|\/(?!\/|\\\\)\S*$)/D`): empty, an http(s) URL
// (no whitespace), or a root-relative path that is neither protocol-relative
// (`//host`) nor backslash-prefixed. Go's RE2 has no lookahead, so the
// "not // and not /\" rule is expressed as an optional first character that
// may not be `/`, `\` or whitespace.
var urlOrEmptyRe = regexp.MustCompile(`^(|https?://[^\s]+|/([^\s/\\][^\s]*)?)$`)

// ImageURLSchemes is v11 UrlSchemeGuard::IMAGE_URL_SCHEMES for pic/logo: the
// generic http/https plus v10's `mac:` stored-image protocol.
var ImageURLSchemes = []string{"http", "https", "mac"}

// GenericURLSchemes is v11 UrlSchemeGuard::GENERIC_URL_SCHEMES for
// pic_screenshot items: plain web addresses only.
var GenericURLSchemes = []string{"http", "https"}

// isAllowedScheme mirrors v11 UrlSchemeGuard::isAllowedScheme: a value without
// a scheme header is always allowed; a value with one is allowed only when the
// lowercase scheme is in allowedSchemes. The judgement normalizes HTML /
// percent / full-width encodings so javascript&#58; / javascript%3A /
// javascript： all reduce to javascript: and are rejected. The original string
// is stored unchanged by the caller.
func isAllowedScheme(u string, allowedSchemes []string) bool {
	normalized := normalizeForJudgement(u)
	m := schemeRe.FindStringSubmatch(normalized)
	if m == nil {
		return true
	}
	scheme := strings.ToLower(m[1])
	for _, a := range allowedSchemes {
		if a == scheme {
			return true
		}
	}
	return false
}

// normalizeForJudgement runs the v11 decode loop (numeric refs -> HTML
// entities -> percent decoding, up to 3 rounds), then folds Unicode
// compatibility forms (NFKC) and strips leading whitespace. The result is only
// used for the scheme judgement, never stored.
func normalizeForJudgement(s string) string {
	current := s
	for round := 0; round < 3; round++ {
		decoded := rawURLDecode(html.UnescapeString(decodeNumericCharRefs(current)))
		if decoded == current {
			break
		}
		current = decoded
	}
	return strings.TrimLeftFunc(norm.NFKC.String(current), unicode.IsSpace)
}

// decodeNumericCharRefs replicates v11's conservative decoding of
// semicolon-less numeric character references (see UrlSchemeGuard). Go's
// html.UnescapeString alone greedily parses javascript&#x3aalert(1) as U+03AA
// (Ϊ) and would let the attack slip past the scheme check.
func decodeNumericCharRefs(s string) string {
	return numericCharRefRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := numericCharRefRe.FindStringSubmatch(m)
		isHex := sub[2] != ""
		digits := sub[2]
		if !isHex {
			digits = sub[1]
		}
		trailing := ""

		if sub[3] == "" {
			significant := strings.TrimLeft(digits, "0")
			maxSigLen := 3
			if isHex {
				maxSigLen = 2
			}
			if len(significant) > maxSigLen {
				keepLen := len(digits) - len(significant) + maxSigLen
				trailing = digits[keepLen:]
				digits = digits[:keepLen]
			}
		}

		base := 10
		if isHex {
			base = 16
		}
		cp, err := strconv.ParseUint(digits, base, 32)
		if err != nil {
			return m
		}
		if cp == 0 || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) {
			return m
		}
		return string(rune(cp)) + trailing
	})
}

// rawURLDecode is PHP rawurldecode (percent decoding only — unlike
// url.QueryUnescape it does not turn '+' into space, and unlike
// url.PathUnescape it leaves malformed sequences untouched instead of failing).
func rawURLDecode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHexByte(s[i+1]) && isHexByte(s[i+2]) {
			b.WriteByte(unhexByte(s[i+1])<<4 | unhexByte(s[i+2]))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHexByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func unhexByte(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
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
