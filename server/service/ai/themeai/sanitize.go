package themeai

import (
	"regexp"
	"strings"
	"unicode"
)

// Color keys and font stack / font-size bounds mirroring v11
// ThemeDesignSanitizer (app/common/service/themedesign/ThemeDesignSanitizer.php),
// duplicated here so this slice stays self-contained against the not-yet-ported
// D06 sanitizer. They are the whitelist that governs which AI output / detected
// values survive sanitization.
var colorKeys = []string{"accent", "accent_ink", "bg", "surface", "surface_2", "text", "text_muted", "border"}

// fontStacks is the v11 FONT_STACKS keys, in display order. The first entry is
// the fallback font.
var fontStacks = []string{
	"Inter, 'Noto Sans SC', system-ui, sans-serif",
	"'Noto Sans SC', system-ui, sans-serif",
	"'Microsoft YaHei','微软雅黑', system-ui, sans-serif",
	"Georgia,'Noto Serif SC', serif",
	"KaiTi,'楷体',STKaiti,'华文楷体',KaiTi_GB2312,serif",
	"system-ui,-apple-system,'Segoe UI', sans-serif",
}

const (
	fontSizeMin     = 12
	fontSizeMax     = 22
	fontSizeDefault = 16
)

// defaultScheme is the v11 indigo preset (DEFAULT_SCHEME).
var defaultScheme = map[string]string{
	"accent": "#4f46e5", "accent_ink": "#ffffff", "bg": "#f4f6f9", "surface": "#ffffff",
	"surface_2": "#eef1f6", "text": "#1a1d23", "text_muted": "#6b7280", "border": "#e5e8ee",
}

// darkScheme is the v11 dark fallback used by sanitizeDetected when is_dark.
var darkScheme = map[string]string{
	"accent": "#6366f1", "accent_ink": "#ffffff", "bg": "#0f1115", "surface": "#171a21",
	"surface_2": "#1f2330", "text": "#f3f4f6", "text_muted": "#9aa0ac", "border": "#2a2f3a",
}

// sectionKeys is the v11 SECTION_KEYS directory used only by the
// generate-design system prompt.
var sectionKeys = []string{
	"hero", "vod_hot", "vod_latest", "rank_week", "art_list", "topic_list",
	"live_list", "manga_list", "rank_modules", "website_list", "gbook_list",
}

// Length caps mirroring v11 ThemeAiService / ThemeImagePrompt.
const (
	specMaxLength       = 12000
	detectSpecMaxLength = 6000
	themeNameMax        = 60
	imageMessageMax     = 600
	imageSiteNameMax    = 60
	imageTotalMax       = 2000
	dirMaxLen           = 32
)

// Detect image whitelist and size cap (v11 DETECT_IMAGE_TYPES / MAX_BYTES).
var detectImageTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}

const detectImageMaxBytes = 8 * 1024 * 1024

// validHexRegexp is v11 validHex: `#` plus 3..8 hex digits.
var validHexRegexp = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// dirLowerAlnumRe matches runes that survive theme-dir normalization ([^a-z0-9_-]).
var dirLowerAlnumRe = regexp.MustCompile(`[^a-z0-9_-]`)

// stripTags removes HTML/XML tags, the Go equivalent of PHP strip_tags for the
// sanitizer's purposes (the input is freeform text, not trusted HTML).
func stripTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// htmlSpecialChars is the ENT_QUOTES htmlspecialchars mapping (PHP default
// double_encode=true), applied after stripTags for the non-URL branch of
// filterXss.
func htmlSpecialChars(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#039;",
	)
	return r.Replace(s)
}

// urlSchemeRe matches the v11 filterXss explicit-scheme prefix (case-insensitive):
// http:// https:// ftp:// // mac:.
var urlSchemeRe = regexp.MustCompile(`(?i)^(https?://|ftp://|//|mac:)`)

// domainAtStartRe matches the v11 filterXss bare-domain heuristic: a domain at
// the start of the string, followed by a path/query delimiter or end.
var domainAtStartRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9\-.]*\.[a-zA-Z]{2,}(/|\?|&|=|$)`)

// isURLShaped mirrors v11 GbookText::filterXss's URL detection: an explicit
// scheme prefix, a scheme marker anywhere, or a leading bare domain.
func isURLShaped(s string) bool {
	if urlSchemeRe.MatchString(s) {
		return true
	}
	if strings.Contains(s, "://") {
		return true
	}
	return domainAtStartRe.MatchString(s)
}

// filterXss mirrors v11 GbookText::filterXss: URL-shaped input is only
// strip-tagged (no escaping), everything else is strip-tagged then
// html-special-chars-escaped; both are trimmed.
func filterXss(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	if isURLShaped(t) {
		return strings.TrimSpace(stripTags(t))
	}
	return strings.TrimSpace(htmlSpecialChars(stripTags(t)))
}

// validHex mirrors v11 ThemeDesignSanitizer::validHex.
func validHex(v any) bool {
	s, ok := v.(string)
	return ok && validHexRegexp.MatchString(s)
}

// normalizeHex mirrors v11 ThemeAiService::normalizeHex: a 3/4-digit hex is
// doubled, a 6/8-digit hex is truncated to 6, all lowercased; a non-hex value
// is returned as-is (callers validate first).
func normalizeHex(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	m := validHexRegexp.FindStringSubmatch(v)
	if m == nil {
		return v
	}
	h := v[1:]
	switch len(h) {
	case 3, 4:
		h = h[:1] + h[:1] + h[1:2] + h[1:2] + h[2:3] + h[2:3]
	case 6, 7, 8:
		h = h[:6]
	}
	return "#" + h
}

// truncateRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// runeLen returns the UTF-8 rune count (mb_strlen).
func runeLen(s string) int {
	return len([]rune(s))
}

// stripControl removes the control/format characters the ai_task prompt column
// rejects (mirroring the task package's disallowed set): ASCII C0 (except LF in
// multiline mode), DEL, U+2028/U+2029, and Unicode Cf except the three allowed
// formatting marks.
func stripControl(s string, multiline bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' && multiline:
			b.WriteRune(r)
		case r < 0x20 || r == 0x7F:
			// dropped
		case r == 0x2028 || r == 0x2029:
			// dropped
		case r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r):
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
