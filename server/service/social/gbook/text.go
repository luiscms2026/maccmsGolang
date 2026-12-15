package gbook

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// This file ports the v10 GbookText shape (app/common/util/GbookText.php)
// needed by the submit path: escapeHTML (htmlentities), FilterXss
// (mac_filter_xss), ForStorage (filterXss(htmlentities(x))) and Restore
// (mac_restore_htmlfilter). The round-trip matters because v10 stores the
// double-escaped form and the frontend renders Restore's output raw.
//
// Approximation (documented for the integrator): PHP htmlentities also maps
// named entities for the Latin-1 range (é -> &eacute;) and a handful of symbol
// entities; escapeHTML only escapes the five ASCII special chars & < > " '.
// For CJK guestbook text (the dominant case) the two coincide. Named-entity
// encoding affects only the measured column width of accented Latin input and
// can be added if exact parity is required.

// escapeHTML escapes the five ASCII special characters with PHP
// htmlspecialchars/htmlentities ENT_QUOTES forms (&#039; and &quot;, not Go
// html.EscapeString's &#39;/&#34;), so the stored shape and column-width
// measurement match v11.
func escapeHTML(s string) string {
	var b strings.Builder
	b.Grow(len(s))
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

// stripTags removes HTML tags, mirroring PHP strip_tags for the shapes that
// reach the submit path. After escapeHTML no raw '<' survives in content, so
// this is a no-op for the common case; it only matters when FilterXss is
// applied to already-tag-bearing input (the URL branch keeps text, strips
// tags). script/style blocks are removed together with their content, matching
// strip_tags' never-reported-content behaviour for those tags.
var (
	scriptRe = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	styleRe  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	anyTagRe = regexp.MustCompile(`(?s)<[^>]*>`)
)

func stripTags(s string) string {
	s = scriptRe.ReplaceAllString(s, "")
	s = styleRe.ReplaceAllString(s, "")
	return anyTagRe.ReplaceAllString(s, "")
}

// urlShapeRe ports mac_filter_xss's URL detection:
//   - ^(https?://|ftp://|//|mac:)i
//   - contains "://"
//   - ^[a-zA-Z0-9][a-zA-Z0-9\-.\.]*\.[a-zA-Z]{2,}(/|\?|&|=|$)
var urlShapeRe = regexp.MustCompile(`^(?i:(https?://|ftp://|//|mac:))|^(?i:[a-zA-Z0-9][a-zA-Z0-9\-.]*\.[a-zA-Z]{2,})([/?&=]|$)`)

// isURLShape reports whether trimmed is "URL-shaped" per mac_filter_xss.
func isURLShape(trimmed string) bool {
	if strings.Contains(trimmed, "://") {
		return true
	}
	return urlShapeRe.MatchString(trimmed)
}

// FilterXss ports v10 mac_filter_xss(): URL-shaped text is only strip_tags'd;
// everything else is htmlspecialchars(strip_tags(...), ENT_QUOTES), both
// trimmed.
func FilterXss(text string) string {
	trimmed := strings.Trim(text, phpTrimChars)
	if trimmed == "" {
		return ""
	}
	if isURLShape(trimmed) {
		return strings.Trim(stripTags(trimmed), phpTrimChars)
	}
	return strings.Trim(escapeHTML(stripTags(trimmed)), phpTrimChars)
}

// ForStorage returns the v10 submit storage shape: FilterXss(escapeHTML(x)).
func ForStorage(text string) string {
	return FilterXss(escapeHTML(text))
}

// Restore ports v10 mac_restore_htmlfilter plus issue #1758's hardening: if the
// text contains "&amp;" (case-insensitive) it is decoded one level; if the
// result still contains a raw '<', it is re-escaped without double-encoding
// existing entities. The submit path's double-escaped form therefore decodes to
// a single-escaped form (safe to render raw), never to a raw tag.
func Restore(text string) string {
	if strings.Contains(strings.ToLower(text), "&amp;") {
		text = decodeEntities(text)
	}
	if strings.Contains(text, "<") {
		return escapeHTMLNoDouble(text)
	}
	return text
}

// decodeEntities decodes the entities produced by escapeHTML (and Go's numeric
// &#39;/&#34; variants from migrated rows) one level, mirroring PHP
// htmlspecialchars_decode(..., ENT_QUOTES).
func decodeEntities(s string) string {
	r := strings.NewReplacer(
		"&amp;", "&",
		"&lt;", "<",
		"&gt;", ">",
		"&quot;", "\"",
		"&#039;", "'",
		"&#39;", "'",
		"&#034;", "\"",
		"&#34;", "\"",
	)
	return r.Replace(s)
}

// escapeHTMLNoDouble escapes raw '<', '>', '"', '\” and '&' but leaves an '&'
// that already starts a valid entity untouched, mirroring htmlspecialchars(
// ..., ENT_QUOTES, double_encode=false). decodeEntities has already reduced the
// five HTML specials to their literal chars, so an existing entity here is a
// named/numeric reference that htmlspecialchars_decode left alone.
func escapeHTMLNoDouble(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		switch s[i] {
		case '<':
			b.WriteString("&lt;")
			i++
		case '>':
			b.WriteString("&gt;")
			i++
		case '"':
			b.WriteString("&quot;")
			i++
		case '\'':
			b.WriteString("&#039;")
			i++
		case '&':
			if m := entityHeadRe.FindString(s[i:]); m != "" {
				b.WriteString(m)
				i += len(m)
			} else {
				b.WriteString("&amp;")
				i++
			}
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			b.WriteString(s[i : i+size])
			i += size
		}
	}
	return b.String()
}

// entityHeadRe matches a named or numeric character reference at the start of
// s, mirroring PHP double_encode=false's notion of an existing entity.
var entityHeadRe = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[a-zA-Z][a-zA-Z0-9]*);`)

// phpTrimChars is PHP trim()'s default character list.
const phpTrimChars = " \t\n\r\x00\x0B"
