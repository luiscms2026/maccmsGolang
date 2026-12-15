// Package metadata holds the pure social-metadata field-mapping slice (D05)
// that mirrors v11's app/common/util/SocialMeta (issue #1257): the Open Graph
// / Twitter Card meta tags and the schema.org JSON-LD block emitted on detail
// pages. It is a stateless helper with no database, cache, config-store or
// HTTP dependency, so it is safe to reuse from both the server-side page
// context and the SSR rendering pipeline. It deliberately does not wire into
// any admin interface or shared service registry.
//
// The field mapping reproduces v10's template/default/html/widget/seos.html
// (the `$__og_t()` / `$__dump_ld()` helpers) and the per-page-type branches
// that v11's SocialMeta::KINDS encodes:
//
//	vod   -> og:type=video.other, JSON-LD @type=VideoObject
//	art   -> og:type=article,     JSON-LD @type=Article
//	topic -> og:type=article,     JSON-LD @type=CollectionPage
//	actor -> og:type=profile,     JSON-LD @type=Person
//
// Empty values are never emitted: a page without a cover produces no
// og:image/twitter:image, and a page whose absolute URL cannot be built
// (site.url unconfigured) produces no og:url. Absolute addresses use the
// site.url scheme + host + non-default port as the prefix (issue #1224), never
// the request Host.
package metadata

import (
	"html"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DefaultPlainLength is v11 SocialMeta::plain()'s default truncation length
// for description fields (150 characters, matching v10's
// mac_substring(mac_filter_html(...), 150)).
const DefaultPlainLength = 150

// Page kinds accepted by Render. Any other value produces an empty string,
// mirroring SocialMeta::render()'s `!isset(self::KINDS[$kind])` guard.
const (
	KindVod   = "vod"
	KindArt   = "art"
	KindTopic = "topic"
	KindActor = "actor"
)

// kinds maps a page kind to its [og:type, JSON-LD @type] pair, in the exact
// order SocialMeta::KINDS declares them.
var kinds = map[string][2]string{
	KindVod:   {"video.other", "VideoObject"},
	KindArt:   {"article", "Article"},
	KindTopic: {"article", "CollectionPage"},
	KindActor: {"profile", "Person"},
}

// phpTrimChars is PHP trim()'s default character mask `" \t\n\r\0\x0B"`. It is
// used for both SocialMeta::siteBase()'s and SocialMeta::absolute()'s input
// trimming and for the final trim() inside plain(); all three rely on the
// narrower PHP default, not Go's Unicode-aware strings.TrimSpace.
const phpTrimChars = " \t\n\r\x00\x0B"

// SiteBase mirrors v11 SocialMeta::siteBase(): it reduces a site.url value to
// the scheme + host + non-default port prefix used for absolute page and image
// addresses. `https://a.test:8443/cms/` becomes `https://a.test:8443`; the
// default port is omitted (https→443, http→80); a scheme other than http(s),
// a missing host, or an unparseable authority yield "".
func SiteBase(siteURL string) string {
	scheme, host, port, hasPort, ok := parseAuthority(strings.Trim(siteURL, phpTrimChars))
	if !ok || (scheme != "http" && scheme != "https") || host == "" {
		return ""
	}
	if hasPort {
		def := 80
		if scheme == "https" {
			def = 443
		}
		if port != def {
			host += ":" + strconv.Itoa(port)
		}
	}
	return scheme + "://" + host
}

// Absolute mirrors v11 SocialMeta::absolute(): a site-relative path is joined
// onto the site base (a missing leading slash is added), an already absolute
// http(s) URL is returned unchanged, a protocol-relative `//` URL inherits the
// base's scheme, and an empty base yields "" (v10 emitted a relative address
// when it had no domain, which social platforms reject — v11 returns "").
func Absolute(url, base string) string {
	url = strings.Trim(url, phpTrimChars)
	if url == "" || hasHTTPSchemePrefix(url) {
		return url
	}
	if base == "" {
		return ""
	}
	if strings.HasPrefix(url, "//") {
		if strings.HasPrefix(base, "https://") {
			return "https:" + url
		}
		return "http:" + url
	}
	if strings.HasPrefix(url, "/") {
		return base + url
	}
	return base + "/" + url
}

// Plain mirrors v11 SocialMeta::plain($text, $length = 150): strip HTML tags,
// decode HTML entities (quotes included), collapse every run of Unicode
// whitespace to a single ASCII space, trim the PHP default mask, then keep the
// first length UTF-8 characters (multibyte-safe, no ellipsis).
func Plain(text string) string {
	return plainN(text, DefaultPlainLength)
}

// Render mirrors v11 SocialMeta::render(): it returns the Open Graph /
// Twitter Card meta tags and the schema.org JSON-LD script block for one page.
//
//   - title is first stripped/de-encoded and truncated to 255 characters; if
//     it becomes empty, or kind is not one of vod/art/topic/actor, Render
//     returns "" (no partial output).
//   - description follows plain() at DefaultPlainLength; when empty it falls
//     back to the title (mirroring v11's `$description = $title`).
//   - url and image are emitted verbatim (they are expected to already be
//     absolute); an empty value omits the corresponding og:/twitter: field and
//     the JSON-LD address/thumbnail/image field.
//
// The og:/twitter: contents are escaped with HTMLSPECIALCHARS semantics
// (ENT_QUOTES|ENT_SUBSTITUTE, double-encode on). The JSON-LD block applies
// v11's json_encode flags (JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES|
// JSON_HEX_TAG|JSON_HEX_AMP|JSON_HEX_APOS), so a title that decodes to
// `</script><script>…` can never close the script block early.
func Render(kind, title, description, url, image string) string {
	t := plainN(title, 255)
	pair, ok := kinds[kind]
	if t == "" || !ok {
		return ""
	}
	d := plainN(description, DefaultPlainLength)
	if d == "" {
		d = t
	}
	ogType, ldType := pair[0], pair[1]

	var b strings.Builder
	b.WriteString(property("og:type", ogType))
	b.WriteString(property("og:title", t))
	b.WriteString(property("og:description", d))
	b.WriteString(property("og:url", url))
	b.WriteString(property("og:image", image))
	b.WriteString(name("twitter:card", "summary_large_image"))
	b.WriteString(name("twitter:title", t))
	b.WriteString(name("twitter:description", d))
	b.WriteString(name("twitter:image", image))

	// PHP guards the JSON-LD block with `if ($json !== false)`: json_encode
	// returns false when any value is invalid UTF-8, omitting the whole
	// block. title/description are already valid (plainN collapses invalid
	// UTF-8 to ""), so only the verbatim url/image can carry invalid bytes.
	// Without this guard we would emit a script block containing raw invalid
	// UTF-8, which is not valid JSON (RFC 8259 requires UTF-8).
	if utf8.ValidString(url) && utf8.ValidString(image) {
		b.WriteString(`<script type="application/ld+json">`)
		b.WriteString(buildJSONLD(kind, ldType, t, d, image, url))
		b.WriteString("</script>\n")
	}

	return b.String()
}

// plainN is Plain with an explicit truncation length (used by Render for the
// 255-character title and the 150-character description).
func plainN(text string, length int) string {
	t := stripTags(text)
	if !utf8.ValidString(t) {
		// v11 plain() runs preg_replace('/\s+/u', ' ', ...) on the
		// stripped text; the /u modifier returns null on invalid UTF-8,
		// which is then cast to the empty string. Reproduce that here
		// instead of substituting U+FFFD and emitting a title.
		return ""
	}
	t = html.UnescapeString(t)
	t = collapseWhitespace(t)
	t = strings.Trim(t, phpTrimChars)
	return truncateRunes(t, length)
}

// property/name mirror SocialMeta::property()/name(): an empty content omits
// the whole tag; a non-empty content is HTML-escaped.
func property(prop, content string) string {
	if content == "" {
		return ""
	}
	return `<meta property="` + prop + `" content="` + escapeHTML(content) + "\">\n"
}

func name(name, content string) string {
	if content == "" {
		return ""
	}
	return `<meta name="` + name + `" content="` + escapeHTML(content) + "\">\n"
}

// buildJSONLD assembles the schema.org JSON-LD object with the exact key order
// v11's SocialMeta::render() produces, and applies the same escaping so the
// output is byte-identical to PHP's json_encode() with the documented flags.
func buildJSONLD(kind, ldType, title, description, image, url string) string {
	var b strings.Builder
	b.WriteString(`{"@context":"https://schema.org","@type":`)
	b.WriteString(jsonString(ldType))
	if kind == KindArt {
		b.WriteString(`,"headline":`)
		b.WriteString(jsonString(title))
		b.WriteString(`,"description":`)
		b.WriteString(jsonString(description))
		if image != "" {
			b.WriteString(`,"image":[`)
			b.WriteString(jsonString(image))
			b.WriteString(`]`)
		}
		if url != "" {
			b.WriteString(`,"mainEntityOfPage":{"@type":"WebPage","@id":`)
			b.WriteString(jsonString(url))
			b.WriteString(`}`)
		}
	} else {
		b.WriteString(`,"name":`)
		b.WriteString(jsonString(title))
		b.WriteString(`,"description":`)
		b.WriteString(jsonString(description))
		if image != "" {
			key := "image"
			if kind == KindVod {
				key = "thumbnailUrl"
			}
			b.WriteString(`,"` + key + `":`)
			b.WriteString(jsonString(image))
		}
		if url != "" {
			b.WriteString(`,"url":`)
			b.WriteString(jsonString(url))
		}
	}
	b.WriteString(`}`)
	return b.String()
}

// jsonString renders a Go string the way PHP json_encode() does with the flags
// used by SocialMeta::render(): `"` and `\` are escaped, `<` `>` `&` `'` become
// uppercase `\uXXXX` (JSON_HEX_TAG/HEX_AMP/HEX_APOS), `/` is kept raw
// (JSON_UNESCAPED_SLASHES), control bytes < 0x20 become lowercase `\u00XX`,
// and every other byte — including multi-byte UTF-8 — is emitted raw
// (JSON_UNESCAPED_UNICODE).
func jsonString(s string) string {
	const hexDigits = "0123456789abcdef"
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '<':
			b.WriteString(`\u003C`)
		case c == '>':
			b.WriteString(`\u003E`)
		case c == '&':
			b.WriteString(`\u0026`)
		case c == '\'':
			b.WriteString(`\u0027`)
		case c < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// escapeHTML mirrors PHP htmlspecialchars($s, ENT_QUOTES|ENT_SUBSTITUTE,
// 'UTF-8') with the default double_encode=true: & < > " ' are entity-encoded
// (in that order), and any invalid UTF-8 byte sequence becomes U+FFFD —
// Go's range loop already substitutes U+FFFD for invalid sequences, so the
// ENT_SUBSTITUTE behaviour falls out naturally.
func escapeHTML(s string) string {
	var b strings.Builder
	for _, r := range s {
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
			b.WriteString("&#039;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// stripTags mirrors PHP strip_tags(): it removes HTML/PHP tag spans (`<...>`)
// while keeping the text between them. A `<` only starts a tag when the byte
// immediately after it is not ASCII whitespace (space, \t, \n, \r, \f, \v) —
// so `2 < 3` keeps its `<` but `a<b` drops everything from `<` on. A lone `<`
// at end of input is also stripped. Inside a tag, a `>` is ignored while it is
// inside a quoted attribute value.
func stripTags(s string) string {
	var b strings.Builder
	i, n := 0, len(s)
	for i < n {
		if s[i] == '<' {
			// HTML comment `<!-- ... -->`: strip to the closing `-->` (or
			// to end of input when unterminated), mirroring strip_tags().
			if i+3 < n && s[i+1] == '!' && s[i+2] == '-' && s[i+3] == '-' {
				i += 4
				for i < n {
					if i+2 < n && s[i] == '-' && s[i+1] == '-' && s[i+2] == '>' {
						i += 3
						break
					}
					i++
				}
				continue
			}
		}
		if s[i] == '<' && !(i+1 < n && isASCIISpace(s[i+1])) {
			// A tag start (or a lone trailing '<'). Skip past the tag,
			// honouring quoted attribute values.
			i++
			quote := byte(0)
			for i < n {
				c := s[i]
				if c == '\'' || c == '"' {
					if quote == 0 {
						quote = c
					} else if quote == c {
						quote = 0
					}
				} else if c == '>' && quote == 0 {
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// isASCIISpace mirrors the C isspace() set PHP's strip_tags() uses to decide
// whether `<` begins a tag: space, \t, \n, \v, \f, \r. Notably U+00A0 and
// other Unicode spaces are NOT treated as whitespace here (strip_tags is
// byte-oriented), so `<\u00a0` is still a tag start.
func isASCIISpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// collapseWhitespace mirrors preg_replace('/\s+/u', ' ', $text): every run of
// PCRE \s (with the /u modifier) becomes one ASCII space. The set is the UCP
// whitespace list: ASCII 0x09–0x0D and 0x20, plus U+0085, U+00A0, U+1680,
// U+2000–U+200A, U+2028, U+2029, U+202F, U+205F and U+3000.
func collapseWhitespace(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if isUnicodeSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return b.String()
}

func isUnicodeSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ',
		0x0085, 0x00A0, 0x1680,
		0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006,
		0x2007, 0x2008, 0x2009, 0x200A, 0x2028, 0x2029, 0x202F,
		0x205F, 0x3000:
		return true
	}
	return false
}

// truncateRunes keeps the first length UTF-8 characters, mirroring PHP
// mb_substr($s, 0, $length, 'UTF-8').
func truncateRunes(s string, length int) string {
	if length <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= length {
		return s
	}
	return string(rs[:length])
}

// hasHTTPSchemePrefix reports whether url begins with http:// or https://,
// case-insensitively, mirroring SocialMeta::absolute()'s `#^https?://#i`
// check.
func hasHTTPSchemePrefix(s string) bool {
	if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		return true
	}
	return len(s) >= 7 && strings.EqualFold(s[:7], "http://")
}

// parseAuthority extracts scheme, host and port from a URL's authority the way
// PHP parse_url() does for the fields SocialMeta::siteBase() consumes. It is
// intentionally stricter than Go's net/url on a few points where PHP differs:
// the host keeps its original case, a port is accepted only when it is a
// non-negative integer ≤ 65535 (leading digits are kept, trailing non-digits
// are ignored), and an empty host or an out-of-range port makes the whole URL
// unparseable (ok=false).
func parseAuthority(raw string) (scheme, host string, port int, hasPort, ok bool) {
	i := strings.Index(raw, "://")
	if i <= 0 {
		return "", "", 0, false, false
	}
	scheme = asciiLower(raw[:i])
	rest := raw[i+3:]

	// The authority ends at the first '/', '?' or '#'.
	end := len(rest)
	for j := 0; j < len(rest); j++ {
		switch rest[j] {
		case '/', '?', '#':
			end = j
			goto authorityEnd
		}
	}
authorityEnd:
	authority := rest[:end]
	if authority == "" {
		return "", "", 0, false, false
	}
	// Drop userinfo (everything up to the last '@').
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	if authority == "" {
		return "", "", 0, false, false
	}

	// Bracket-wrapped IPv6 host: [::1][:port].
	if strings.HasPrefix(authority, "[") {
		close := strings.IndexByte(authority, ']')
		if close < 0 {
			return "", "", 0, false, false
		}
		host = authority[:close+1]
		if rest := authority[close+1:]; strings.HasPrefix(rest, ":") {
			p, pOK := parsePort(rest[1:])
			if !pOK {
				return "", "", 0, false, false
			}
			port, hasPort = p, true
		}
		return scheme, host, port, hasPort, true
	}

	// host[:port], with the port after the LAST colon (mirrors parse_url).
	colon := strings.LastIndexByte(authority, ':')
	if colon < 0 {
		return scheme, authority, 0, false, true
	}
	host = authority[:colon]
	if host == "" {
		return "", "", 0, false, false
	}
	portStr := authority[colon+1:]
	if portStr == "" {
		// Trailing colon with empty port: PHP drops the colon, no port.
		return scheme, host, 0, false, true
	}
	p, pOK := parsePort(portStr)
	if !pOK {
		return "", "", 0, false, false
	}
	return scheme, host, p, true, true
}

// parsePort mirrors PHP parse_url()'s port parsing: leading decimal digits are
// consumed (trailing non-digits ignored), an all-non-digit value is invalid,
// and a value above 65535 invalidates the whole URL.
func parsePort(s string) (int, bool) {
	p, digits := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		d := int(c - '0')
		if p > (65535-d)/10 {
			return 0, false
		}
		p = p*10 + d
		digits++
	}
	if digits == 0 {
		return 0, false
	}
	return p, true
}

// asciiLower lowercases only A–Z, mirroring PHP strtolower() on a byte string.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
