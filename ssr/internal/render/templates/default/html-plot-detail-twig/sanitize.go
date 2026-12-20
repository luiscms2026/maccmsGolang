package plotdetail

// Faithful re-implementations of the two v11 Twig filters used by
// theme/default/html/plot/detail.twig, without external dependencies:
//
//   - rich_text (ThemeExtension::richText): plain text → htmlspecialchars +
//     nl2br; HTML → HtmlSanitizer::purify() whitelist.
//   - meta_text (ThemeExtension::metaText): HtmlSanitizer::purify() → strip_tags
//     → html_entity_decode → whitespace collapse → N-rune truncation.
//
// HtmlSanitizer::purify() is ezyang/htmlpurifier configured with the
// ALLOWED_HTML whitelist (p,br,b,strong,i,em,u,s,strike,ul,ol,li,blockquote,
// h1-h6,span[style],div[style],a[href|title|target],img[src|alt|title|width|
// height],table,thead,tbody,tr,td,th,pre,code), ALLOWED_CSS (color,
// background-color,text-align,font-weight,font-style,text-decoration) and
// URI.AllowedSchemes {http,https,mac}. The scanner reproduces that contract:
//
//   - text nodes and attribute values are entity-decoded then re-escaped
//     (HTMLPurifier Lexer + Generator round-trip);
//   - line endings are normalized to \n (HTMLPurifier Lexer::normalize);
//   - HTML comments and <!…> declarations are dropped;
//   - a start tag requires '<' immediately followed by an ASCII letter, so
//     '< b >' is literal text (not a <b> tag);
//   - href/src run through the URI whitelist + percent-encoding so control
//     characters cannot smuggle a scheme ("java\tscript:alert(1)" becomes the
//     safe relative "java%20script%3Aalert(1)");
//   - style is validated per-property, dropping url()/expression()/… and any
//     non-whitelisted or invalid declaration, and re-serialized as
//     `prop:value;prop2:value2;`.

import (
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
)

// tagRe matches a real HTML tag (`<p>`, `<br/>`, `</div>`, `<img src=…>`), the
// v11 `str === strip_tags(str)` gate. A bare comparison like `a < b` has no
// matching close-`>` tag and stays plain text, matching PHP strip_tags.
var tagRe = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)

// entityRe matches a character reference (named or numeric) at the start of a
// string — used by escapePlain to preserve existing entities (PHP
// htmlspecialchars double_encode=false).
var entityRe = regexp.MustCompile(`^&(?:#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)

// nl2brReplacer mirrors PHP nl2br(str, false): each newline becomes "<br>"
// followed by the original newline sequence (\r\n → "<br>\r\n", \r → "<br>\r",
// \n → "<br>\n").
var nl2brReplacer = strings.NewReplacer("\r\n", "<br>\r\n", "\r", "<br>\r", "\n", "<br>\n")

// lineEndingReplacer normalizes \r\n and \r to \n (HTMLPurifier
// Lexer::normalize), applied only to the HTML branch.
var lineEndingReplacer = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// cdataSpace mirrors HTMLPurifier AttrDef::parseCDATA: trim + \n\t\r → space.
var cdataSpace = strings.NewReplacer("\n", " ", "\t", " ", "\r", " ")

// richText mirrors v11 ThemeExtension::richText():
//   - no markup → nl2br(htmlspecialchars(str)) (ENT_QUOTES, double_encode off);
//   - markup → HtmlSanitizer::purify(str) (whitelist rebuild).
//
// "markup" is the v11 gate `str !== strip_tags(str)`: a real tag or an HTML
// comment routes to the purify branch (PHP strip_tags removes both).
func richText(s string) template.HTML {
	if !hasMarkup(s) {
		return template.HTML(nl2br(escapePlain(s)))
	}
	return template.HTML(sanitizeHTML(s))
}

// hasMarkup reports whether s contains anything PHP strip_tags would remove: a
// real tag or an HTML comment.
func hasMarkup(s string) bool {
	return tagRe.MatchString(s) || strings.Contains(s, "<!--")
}

// metaText mirrors v11 ThemeExtension::metaText() / SocialMeta::plain():
// purify → strip_tags → entity decode → whitespace collapse → N-rune truncate.
func metaText(s string, length int) string {
	clean := collapseWhitespace(html.UnescapeString(stripTags(sanitizeHTML(s))))
	return truncateRunes(clean, length)
}

// escapePlain mirrors PHP htmlspecialchars(…, ENT_QUOTES | ENT_SUBSTITUTE) with
// double_encode=false — the v11 plain-text rich_text branch: existing character
// references are preserved, everything else is escaped.
func escapePlain(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '&':
			if m := entityRe.FindString(s[i:]); m != "" {
				b.WriteString(m)
				i += len(m)
			} else {
				b.WriteString("&amp;")
				i++
			}
		case c == '<':
			b.WriteString("&lt;")
			i++
		case c == '>':
			b.WriteString("&gt;")
			i++
		case c == '"':
			b.WriteString("&quot;")
			i++
		case c == '\'':
			b.WriteString("&#039;")
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// escapeText escapes the characters that must be escaped in an HTML text node.
// It decodes pre-existing entities first and re-encodes, mirroring
// HTMLPurifier's Lexer + Generator round-trip (raw `&amp;` round-trips to
// `&amp;`, and a numeric reference like `&#65;` is decoded then re-emitted).
func escapeText(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(html.UnescapeString(s))
}

// nl2br mirrors PHP nl2br(str, false): each newline becomes "<br>" followed by
// the original newline sequence.
func nl2br(s string) string {
	return nl2brReplacer.Replace(s)
}

// collapseWhitespace mirrors SocialMeta::plain's `trim(preg_replace('/\s+/u',
// ' ', …))`: split on whitespace and re-join with single spaces (also trims).
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// truncateRunes truncates s to at most n runes (v11 mb_substr(0, n)), dropping
// the remainder (no ellipsis suffix).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// stripTags removes HTML tags from s — a minimal approximation of PHP
// strip_tags, used only to derive the meta description text.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// removedWithContent are dangerous container elements dropped together with
// their content (HTMLPurifier removes script/style content too). Everything
// else not in the whitelist is dropped while its inner text is kept.
var removedWithContent = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true,
	"embed": true, "noscript": true, "template": true, "svg": true,
	"math": true, "applet": true, "base": true, "link": true,
	"meta": true, "title": true, "head": true,
}

// allowedAttrs maps the v11 ALLOWED_HTML whitelist tag → allowed attributes.
// A nil map means the tag accepts no attributes (HTMLPurifier `p` with no
// `[attr]`).
var allowedAttrs = map[string]map[string]bool{
	"p": nil, "br": nil, "b": nil, "strong": nil, "i": nil, "em": nil,
	"u": nil, "s": nil, "strike": nil, "ul": nil, "ol": nil, "li": nil,
	"blockquote": nil,
	"h1":         nil, "h2": nil, "h3": nil, "h4": nil, "h5": nil, "h6": nil,
	"table": nil, "thead": nil, "tbody": nil, "tr": nil, "td": nil,
	"th": nil, "pre": nil, "code": nil,
	"span": {"style": true},
	"div":  {"style": true},
	"a":    {"href": true, "title": true, "target": true},
	"img":  {"src": true, "alt": true, "title": true, "width": true, "height": true},
}

// sanitizeHTML rebuilds the input against the v11 whitelist, returning safe
// HTML (text nodes escaped, disallowed tags/attributes dropped, script/style
// removed with content, unsafe URL schemes neutralized). Line endings are
// normalized to \n first (HTMLPurifier Lexer::normalize).
func sanitizeHTML(s string) string {
	s = lineEndingReplacer.Replace(s)
	var b strings.Builder
	rest := s
	for rest != "" {
		lt := strings.IndexByte(rest, '<')
		if lt < 0 {
			b.WriteString(escapeText(rest))
			break
		}
		b.WriteString(escapeText(rest[:lt]))
		rest = rest[lt:]

		// Comment: drop entirely (HTMLPurifier drops comments).
		if strings.HasPrefix(rest, "<!--") {
			if end := strings.Index(rest, "-->"); end >= 0 {
				rest = rest[end+3:]
				continue
			}
			break
		}

		gt := strings.IndexByte(rest, '>')
		if gt < 0 {
			// Unterminated: emit the '<' as text and stop consuming.
			b.WriteString("&lt;")
			rest = rest[1:]
			continue
		}
		raw := rest[:gt+1]
		rest = rest[gt+1:]

		// Doctype / declaration / processing instruction: drop.
		if strings.HasPrefix(raw, "<!") {
			continue
		}

		// Closing tag: keep only whitelisted names, normalized to lowercase.
		if strings.HasPrefix(raw, "</") {
			if name, ok := parseClosingName(raw); ok {
				if _, allowed := allowedAttrs[name]; allowed {
					b.WriteString("</" + name + ">")
				}
			}
			continue
		}

		name, attrs, _, ok := parseOpenTag(raw)
		if !ok {
			// Not a real tag (`< b >`): escape the '<' and re-process the rest.
			b.WriteString("&lt;")
			rest = raw[1:] + rest
			continue
		}

		if removedWithContent[name] {
			rest = skipElement(rest, name)
			continue
		}

		allowed, isAllowed := allowedAttrs[name]
		if !isAllowed {
			continue // drop tag, keep inner text
		}

		b.WriteString(renderOpenTag(name, attrs, allowed))
	}
	return b.String()
}

// parseClosingName parses "</name>" and returns the lowercase tag name. The
// name must begin immediately after "</" (HTMLPurifier treats "</ b>" as text).
func parseClosingName(raw string) (string, bool) {
	inner := raw[2:]
	if end := strings.IndexByte(inner, '>'); end >= 0 {
		inner = inner[:end]
	}
	if len(inner) == 0 || !isASCIIAlpha(inner[0]) {
		return "", false
	}
	name := strings.ToLower(inner)
	if !validName(name) {
		return "", false
	}
	return name, true
}

// parseOpenTag parses "<name attr…>" (raw still includes the outer < >) and
// returns the lowercase tag name, the raw attribute string, whether the tag is
// self-closing, and whether it parsed as a real tag. '<' must be immediately
// followed by an ASCII letter; '< b >' is literal text (HTMLPurifier/spec).
func parseOpenTag(raw string) (name string, attrStr string, selfClosing, ok bool) {
	inner := raw[1 : len(raw)-1] // strip the outer < >
	if len(inner) == 0 || !isASCIIAlpha(inner[0]) {
		return "", "", false, false
	}
	// Trailing "/" (possibly preceded by whitespace) marks self-closing.
	body := strings.TrimRight(inner, " \t\n\r\f")
	if strings.HasSuffix(body, "/") {
		selfClosing = true
		body = strings.TrimRight(body[:len(body)-1], " \t\n\r\f")
	}
	// Tag name: [a-zA-Z][a-zA-Z0-9-]*.
	end := 1
	for end < len(body) && isNameChar(body[end]) {
		end++
	}
	name = strings.ToLower(body[:end])
	attrStr = strings.TrimSpace(body[end:])
	return name, attrStr, selfClosing, true
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameChar(c byte) bool {
	return isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '-' || c == '_'
}

// validName reports whether a tag/attribute name is a plain ASCII name
// (HTMLPurifier would reject or mangle anything else).
func validName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isNameChar(name[i]) {
			return false
		}
	}
	return true
}

// renderOpenTag rebuilds a whitelisted opening tag, keeping only the allowed
// attributes (with URI-scheme and CSS filtering). The output is HTML 4.01
// (HTMLPurifier HTML.Doctype), so void/self-closing tags serialize without a
// trailing slash (`<br/>` → `<br>`).
func renderOpenTag(name, attrStr string, allowed map[string]bool) string {
	var b strings.Builder
	b.WriteString("<")
	b.WriteString(name)

	for _, a := range parseAttrs(attrStr) {
		if allowed == nil || !allowed[a.name] {
			continue
		}
		// HTMLPurifier's Lexer decodes character references in attribute values
		// before URI/CSS validation; the Generator re-escapes on output.
		val := html.UnescapeString(a.value)
		switch {
		case a.name == "style":
			v := filterStyle(val)
			if v == "" {
				continue // drop empty/invalid style (HTMLPurifier removes it)
			}
			val = v
		case a.name == "href" || a.name == "src":
			norm, ok := sanitizeURI(val)
			if !ok {
				continue // HTMLPurifier drops a disallowed-scheme attribute
			}
			val = norm
		}
		b.WriteString(" " + a.name + `="` + escapeAttr(val) + `"`)
	}

	b.WriteString(">")
	return b.String()
}

// attr is one parsed HTML attribute.
type attr struct {
	name  string
	value string
}

// parseAttrs parses the attribute substring of a tag into [name, value] pairs.
// It handles double/single/unquoted values and bare boolean attributes.
func parseAttrs(s string) []attr {
	var out []attr
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f' || s[i] == '/' || s[i] == '>') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' && s[i] != '/' && s[i] != '>' {
			i++
		}
		name := strings.ToLower(s[start:i])
		if !validName(name) {
			// Skip the malformed attribute entirely.
			i = skipAttrValue(s, i)
			continue
		}

		// Skip whitespace before '='.
		j := i
		for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
			j++
		}
		if j < len(s) && s[j] == '=' {
			j++
			for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
				j++
			}
			if j < len(s) && (s[j] == '"' || s[j] == '\'') {
				quote := s[j]
				j++
				valStart := j
				for j < len(s) && s[j] != quote {
					j++
				}
				out = append(out, attr{name: name, value: s[valStart:j]})
				if j < len(s) {
					j++ // closing quote
				}
				i = j
				continue
			}
			// Unquoted value.
			valStart := j
			for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '\n' && s[j] != '\r' && s[j] != '>' {
				j++
			}
			out = append(out, attr{name: name, value: s[valStart:j]})
			i = j
			continue
		}
		// Bare boolean attribute.
		out = append(out, attr{name: name, value: name})
		i = j
	}
	return out
}

// skipAttrValue advances i past the remainder of a malformed attribute value.
func skipAttrValue(s string, i int) int {
	for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' && s[i] != '>' {
		i++
	}
	return i
}

// escapeAttr escapes an attribute value for double-quoted output (the same
// three characters plus the quote).
func escapeAttr(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

// sanitizeURI mirrors v11 HtmlSanitizer URI handling (AttrDef_URI + URIParser +
// AttrDef::parseCDATA): trim + \n\t\r→space, then whitelist the scheme
// {http,https,mac} and percent-encode relative references so control characters
// cannot smuggle a scheme ("java\tscript:alert(1)" → "java%20script%3Aalert(1)",
// matching HTMLPurifier). Returns the normalized URI and whether the attribute
// is kept (false drops it, like <a href="javascript:…"> → <a>).
func sanitizeURI(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = cdataSpace.Replace(s)
	if s == "" {
		return "", true // v11 keeps an empty href/src verbatim
	}
	scheme, rest := splitScheme(s)
	if scheme != "" {
		lower := strings.ToLower(scheme)
		switch lower {
		case "http", "https", "mac":
			// A scheme with no //authority: http (the default scheme) is dropped
			// and the remainder treated as relative; https/mac require a host
			// (HTMLPurifier scheme validation) and are dropped without one.
			if !strings.HasPrefix(rest, "//") {
				if lower == "http" {
					return encodeRelative(rest), true
				}
				return "", false
			}
			return lower + ":" + rest, true
		default:
			return "", false
		}
	}
	// No scheme: a relative reference (or protocol-relative //host/…). A
	// protocol-relative reference is kept; otherwise percent-encode to
	// neutralize any hidden scheme.
	if strings.HasPrefix(s, "//") {
		return s, true
	}
	return encodeRelative(s), true
}

// splitScheme splits a leading scheme ("http:", "mac:") from the rest. A scheme
// is [a-zA-Z0-9+.-]+ followed by ':'; any other character before ':' means there
// is no scheme (the reference is relative), matching the URIParser regex.
func splitScheme(s string) (scheme, rest string) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' {
			if i == 0 {
				return "", s
			}
			return s[:i], s[i+1:]
		}
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '+' || c == '.' || c == '-' {
			continue
		}
		return "", s
	}
	return "", s
}

// subDelims is the v11 URI.AllowedSymbols default (`!$&'()*+,;=`).
const subDelims = "!$&'()*+,;="

// percentEncode percent-encodes every byte that is not unreserved, not in the
// extra preserve set, and not an existing '%' escape (HTMLPurifier
// PercentEncoder::encode).
func percentEncode(s, extra string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreserved(c) || c == '%' || strings.IndexByte(extra, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == '_' || c == '~'
}

// encodeRelative percent-encodes a scheme-less reference (path + optional
// query + fragment), mirroring HTMLPurifier URI::validate's path-noscheme
// branch: the first path segment uses the stricter nc encoder (so a ':' in the
// first segment — e.g. "java script:…" — becomes %3A), later segments and the
// query/fragment use the wider pchar/qf encoders.
func encodeRelative(s string) string {
	// Split off the fragment, then the query.
	fragment, hasFragment := "", false
	if i := strings.IndexByte(s, '#'); i >= 0 {
		fragment, hasFragment = s[i+1:], true
		s = s[:i]
	}
	query, hasQuery := "", false
	if i := strings.IndexByte(s, '?'); i >= 0 {
		query, hasQuery = s[i+1:], true
		s = s[:i]
	}

	var b strings.Builder
	b.WriteString(encodePathNoScheme(s))
	if hasQuery {
		b.WriteByte('?')
		b.WriteString(percentEncode(query, subDelims+":@/?"))
	}
	if hasFragment {
		b.WriteByte('#')
		b.WriteString(percentEncode(fragment, subDelims+":@/?"))
	}
	return b.String()
}

// encodePathNoScheme percent-encodes a scheme-less path: the first segment uses
// the nc encoder (no ':'/'/'), the remainder (after the first '/') the segment
// encoder (keeps ':'/'/').
func encodePathNoScheme(path string) string {
	if i := strings.IndexByte(path, '/'); i >= 0 {
		return percentEncode(path[:i], subDelims+"@") + percentEncode(path[i:], subDelims+":@/")
	}
	return percentEncode(path, subDelims+"@")
}

// cssUniversal are the CSS-wide keywords HTMLPurifier accepts for any property.
var cssUniversal = map[string]bool{"inherit": true, "initial": true, "unset": true}

// allowedCSSProperties is the v11 ALLOWED_CSS whitelist.
var allowedCSSProperties = map[string]bool{
	"color": true, "background-color": true, "text-align": true,
	"font-weight": true, "font-style": true, "text-decoration": true,
}

// filterStyle validates an inline style value against the v11 ALLOWED_CSS
// whitelist: non-whitelisted properties and invalid values are dropped (last
// duplicate wins, HTMLPurifier CSS.AllowDuplicates=false), and the result is
// re-serialized as `prop:value;prop2:value2;`. Returns "" when nothing survives.
func filterStyle(style string) string {
	style = cdataSpace.Replace(strings.TrimSpace(style))
	if style == "" {
		return ""
	}

	order := make([]string, 0, 4)
	final := make(map[string]string, 4)
	for _, decl := range strings.Split(style, ";") {
		name, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		if !allowedCSSProperties[name] {
			continue
		}
		v, ok := normalizeCSSValue(name, value)
		if !ok {
			continue
		}
		if _, seen := final[name]; !seen {
			order = append(order, name)
		}
		final[name] = v
	}

	var b strings.Builder
	for _, name := range order {
		b.WriteString(name)
		b.WriteByte(':')
		b.WriteString(final[name])
		b.WriteByte(';')
	}
	return b.String()
}

// normalizeCSSValue validates a single CSS declaration value for a whitelisted
// property, returning the normalized value (lowercased keyword, hex color,
// re-serialized color function, or text-decoration token list).
func normalizeCSSValue(prop, value string) (string, bool) {
	lower := strings.ToLower(value)
	if cssUniversal[lower] {
		return lower, true
	}
	switch prop {
	case "color":
		return normalizeColor(value)
	case "background-color":
		if lower == "transparent" {
			return "transparent", true
		}
		return normalizeColor(value)
	case "text-align":
		return enumValue(value, "left", "right", "center", "justify")
	case "font-weight":
		return enumValue(value, "normal", "bold", "bolder", "lighter",
			"100", "200", "300", "400", "500", "600", "700", "800", "900")
	case "font-style":
		return enumValue(value, "normal", "italic", "oblique")
	case "text-decoration":
		return normalizeTextDecoration(value)
	}
	return "", false
}

// enumValue lowercases value and returns it if it is one of the allowed
// keywords (HTMLPurifier AttrDef_Enum, case-insensitive).
func enumValue(value string, allowed ...string) (string, bool) {
	lower := strings.ToLower(value)
	for _, a := range allowed {
		if lower == a {
			return lower, true
		}
	}
	return "", false
}

// normalizeTextDecoration mirrors HTMLPurifier AttrDef_CSS_TextDecoration:
// exactly "none" → "none"; otherwise keep only the {line-through, overline,
// underline} tokens joined by single spaces (empty → invalid).
func normalizeTextDecoration(value string) (string, bool) {
	lower := strings.ToLower(cdataSpace.Replace(strings.TrimSpace(value)))
	if lower == "none" {
		return "none", true
	}
	var kept []string
	for _, part := range strings.Fields(lower) {
		switch part {
		case "line-through", "overline", "underline":
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, " "), true
}

// normalizeColor mirrors HTMLPurifier AttrDef_CSS_Color: named color → hex
// keyword; rgb()/rgba()/hsl()/hsla() args validated and re-serialized without
// spaces; #rgb/#rrggbb (or a bare 3/6 hex-digit string).
func normalizeColor(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	if hex, ok := cssColorKeywords[strings.ToLower(value)]; ok {
		return hex, true
	}
	if fn, ok := parseColorFunc(value); ok {
		return fn, true
	}
	return normalizeHexColor(value)
}

// normalizeHexColor validates a #rgb/#rrggbb color (a bare 3/6 hex-digit string
// is accepted, like HTMLPurifier) and returns it with the '#' prefix, preserving
// case.
func normalizeHexColor(value string) (string, bool) {
	hex := value
	if hex[0] == '#' {
		hex = hex[1:]
	} else {
		value = "#" + value
	}
	if len(hex) != 3 && len(hex) != 6 {
		return "", false
	}
	for i := 0; i < len(hex); i++ {
		if !isHexDigit(hex[i]) {
			return "", false
		}
	}
	return value, true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// parseColorFunc validates and re-serializes a rgb()/rgba()/hsl()/hsla() color
// (HTMLPurifier AttrDef_CSS_Color): channels are clamped to range and joined
// without spaces.
func parseColorFunc(value string) (string, bool) {
	if !strings.HasSuffix(value, ")") {
		return "", false
	}
	open := strings.IndexByte(value, '(')
	if open < 0 {
		return "", false
	}
	fn := strings.ToLower(strings.TrimSpace(value[:open]))
	if fn != "rgb" && fn != "rgba" && fn != "hsl" && fn != "hsla" {
		return "", false
	}
	inside := strings.TrimSpace(value[open+1 : len(value)-1])
	parts := strings.Split(inside, ",")
	hasAlpha := strings.HasSuffix(fn, "a")
	want := 3
	if hasAlpha {
		want = 4
	}
	if len(parts) != want {
		return "", false
	}
	isHSL := strings.HasPrefix(fn, "hsl")

	out := make([]string, 0, want)
	rgbType := byte(0) // 0 unknown, 'p' percentage, 'i' integer (rgb family only)
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return "", false
		}
		if hasAlpha && i == want-1 {
			v, ok := clampAlpha(p)
			if !ok {
				return "", false
			}
			out = append(out, v)
			continue
		}

		var wantPct bool
		var max int
		if isHSL {
			wantPct = i > 0 // hue is an integer; saturation/lightness are percentages
			if i == 0 {
				max = 360
			} else {
				max = 100
			}
		} else {
			wantPct = strings.HasSuffix(p, "%")
			max = 255
			if wantPct {
				max = 100
			}
		}

		if wantPct {
			if !strings.HasSuffix(p, "%") {
				return "", false
			}
			num, ok := parseFloat(p[:len(p)-1])
			if !ok {
				return "", false
			}
			out = append(out, formatFloat(clampFloat(num, 0, float64(max)))+"%")
			if !isHSL {
				if rgbType == 0 {
					rgbType = 'p'
				} else if rgbType != 'p' {
					return "", false
				}
			}
		} else {
			if strings.HasSuffix(p, "%") {
				return "", false
			}
			n, ok := parseInteger(p)
			if !ok {
				return "", false
			}
			out = append(out, strconv.Itoa(clampInt(n, 0, max)))
			if !isHSL {
				if rgbType == 0 {
					rgbType = 'i'
				} else if rgbType != 'i' {
					return "", false
				}
			}
		}
	}
	return fn + "(" + strings.Join(out, ",") + ")", true
}

// clampAlpha validates and clamps an alpha channel value to [0,1]
// (HTMLPurifier AttrDef_CSS_AlphaValue).
func clampAlpha(s string) (string, bool) {
	n, ok := parseFloat(s)
	if !ok {
		return "", false
	}
	return formatFloat(clampFloat(n, 0, 1)), true
}

func parseInteger(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseFloat(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

func clampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func clampFloat(n, lo, hi float64) float64 {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// skipElement advances rest past the matching closing tag of the (removed)
// element name. If the element is never closed, everything to the end is
// removed — the same fail-closed behaviour as HTMLPurifier for a dangling
// script/style.
func skipElement(rest, name string) string {
	open := regexp.MustCompile(`(?i)<` + regexp.QuoteMeta(name) + `([\s>/])`)
	depth := 1
	for rest != "" {
		lt := strings.IndexByte(rest, '<')
		if lt < 0 {
			return ""
		}
		rest = rest[lt:]
		gt := strings.IndexByte(rest, '>')
		if gt < 0 {
			return ""
		}
		tag := rest[:gt+1]
		rest = rest[gt+1:]

		if strings.HasPrefix(tag, "</") {
			if n, ok := parseClosingName(tag); ok && n == name {
				depth--
				if depth == 0 {
					return rest
				}
			}
			continue
		}
		if open.MatchString(tag) {
			depth++
		}
	}
	return ""
}

// cssColorKeywords is the v11 Core.ColorKeywords default table (lowercase name
// → uppercase #RRGGBB), reproduced so named colors normalize exactly like
// HTMLPurifier.
var cssColorKeywords = map[string]string{
	"aliceblue":            "#F0F8FF",
	"antiquewhite":         "#FAEBD7",
	"aqua":                 "#00FFFF",
	"aquamarine":           "#7FFFD4",
	"azure":                "#F0FFFF",
	"beige":                "#F5F5DC",
	"bisque":               "#FFE4C4",
	"black":                "#000000",
	"blanchedalmond":       "#FFEBCD",
	"blue":                 "#0000FF",
	"blueviolet":           "#8A2BE2",
	"brown":                "#A52A2A",
	"burlywood":            "#DEB887",
	"cadetblue":            "#5F9EA0",
	"chartreuse":           "#7FFF00",
	"chocolate":            "#D2691E",
	"coral":                "#FF7F50",
	"cornflowerblue":       "#6495ED",
	"cornsilk":             "#FFF8DC",
	"crimson":              "#DC143C",
	"cyan":                 "#00FFFF",
	"darkblue":             "#00008B",
	"darkcyan":             "#008B8B",
	"darkgoldenrod":        "#B8860B",
	"darkgray":             "#A9A9A9",
	"darkgrey":             "#A9A9A9",
	"darkgreen":            "#006400",
	"darkkhaki":            "#BDB76B",
	"darkmagenta":          "#8B008B",
	"darkolivegreen":       "#556B2F",
	"darkorange":           "#FF8C00",
	"darkorchid":           "#9932CC",
	"darkred":              "#8B0000",
	"darksalmon":           "#E9967A",
	"darkseagreen":         "#8FBC8F",
	"darkslateblue":        "#483D8B",
	"darkslategray":        "#2F4F4F",
	"darkslategrey":        "#2F4F4F",
	"darkturquoise":        "#00CED1",
	"darkviolet":           "#9400D3",
	"deeppink":             "#FF1493",
	"deepskyblue":          "#00BFFF",
	"dimgray":              "#696969",
	"dimgrey":              "#696969",
	"dodgerblue":           "#1E90FF",
	"firebrick":            "#B22222",
	"floralwhite":          "#FFFAF0",
	"forestgreen":          "#228B22",
	"fuchsia":              "#FF00FF",
	"gainsboro":            "#DCDCDC",
	"ghostwhite":           "#F8F8FF",
	"gold":                 "#FFD700",
	"goldenrod":            "#DAA520",
	"gray":                 "#808080",
	"grey":                 "#808080",
	"green":                "#008000",
	"greenyellow":          "#ADFF2F",
	"honeydew":             "#F0FFF0",
	"hotpink":              "#FF69B4",
	"indianred":            "#CD5C5C",
	"indigo":               "#4B0082",
	"ivory":                "#FFFFF0",
	"khaki":                "#F0E68C",
	"lavender":             "#E6E6FA",
	"lavenderblush":        "#FFF0F5",
	"lawngreen":            "#7CFC00",
	"lemonchiffon":         "#FFFACD",
	"lightblue":            "#ADD8E6",
	"lightcoral":           "#F08080",
	"lightcyan":            "#E0FFFF",
	"lightgoldenrodyellow": "#FAFAD2",
	"lightgray":            "#D3D3D3",
	"lightgrey":            "#D3D3D3",
	"lightgreen":           "#90EE90",
	"lightpink":            "#FFB6C1",
	"lightsalmon":          "#FFA07A",
	"lightseagreen":        "#20B2AA",
	"lightskyblue":         "#87CEFA",
	"lightslategray":       "#778899",
	"lightslategrey":       "#778899",
	"lightsteelblue":       "#B0C4DE",
	"lightyellow":          "#FFFFE0",
	"lime":                 "#00FF00",
	"limegreen":            "#32CD32",
	"linen":                "#FAF0E6",
	"magenta":              "#FF00FF",
	"maroon":               "#800000",
	"mediumaquamarine":     "#66CDAA",
	"mediumblue":           "#0000CD",
	"mediumorchid":         "#BA55D3",
	"mediumpurple":         "#9370DB",
	"mediumseagreen":       "#3CB371",
	"mediumslateblue":      "#7B68EE",
	"mediumspringgreen":    "#00FA9A",
	"mediumturquoise":      "#48D1CC",
	"mediumvioletred":      "#C71585",
	"midnightblue":         "#191970",
	"mintcream":            "#F5FFFA",
	"mistyrose":            "#FFE4E1",
	"moccasin":             "#FFE4B5",
	"navajowhite":          "#FFDEAD",
	"navy":                 "#000080",
	"oldlace":              "#FDF5E6",
	"olive":                "#808000",
	"olivedrab":            "#6B8E23",
	"orange":               "#FFA500",
	"orangered":            "#FF4500",
	"orchid":               "#DA70D6",
	"palegoldenrod":        "#EEE8AA",
	"palegreen":            "#98FB98",
	"paleturquoise":        "#AFEEEE",
	"palevioletred":        "#DB7093",
	"papayawhip":           "#FFEFD5",
	"peachpuff":            "#FFDAB9",
	"peru":                 "#CD853F",
	"pink":                 "#FFC0CB",
	"plum":                 "#DDA0DD",
	"powderblue":           "#B0E0E6",
	"purple":               "#800080",
	"rebeccapurple":        "#663399",
	"red":                  "#FF0000",
	"rosybrown":            "#BC8F8F",
	"royalblue":            "#4169E1",
	"saddlebrown":          "#8B4513",
	"salmon":               "#FA8072",
	"sandybrown":           "#F4A460",
	"seagreen":             "#2E8B57",
	"seashell":             "#FFF5EE",
	"sienna":               "#A0522D",
	"silver":               "#C0C0C0",
	"skyblue":              "#87CEEB",
	"slateblue":            "#6A5ACD",
	"slategray":            "#708090",
	"slategrey":            "#708090",
	"snow":                 "#FFFAFA",
	"springgreen":          "#00FF7F",
	"steelblue":            "#4682B4",
	"tan":                  "#D2B48C",
	"teal":                 "#008080",
	"thistle":              "#D8BFD8",
	"tomato":               "#FF6347",
	"turquoise":            "#40E0D0",
	"violet":               "#EE82EE",
	"wheat":                "#F5DEB3",
	"white":                "#FFFFFF",
	"whitesmoke":           "#F5F5F5",
	"yellow":               "#FFFF00",
	"yellowgreen":          "#9ACD32",
}
