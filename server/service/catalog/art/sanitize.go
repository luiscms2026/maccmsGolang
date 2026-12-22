package art

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// selfClosingRawTagRe matches self-closing non-void elements. x/net/html treats
// iframe/script/style/etc. as raw-text elements: a self-closing <iframe/> enters
// raw-text mode and would swallow the rest of the document. Expanding it to
// <iframe></iframe> lets skipElement drop exactly the element and keep the
// following sibling content.
var selfClosingRawTagRe = regexp.MustCompile(`(?is)<(iframe|script|style|object|embed|textarea|title|xmp|noembed|noframes|noscript|plaintext|form|select|option|video|audio)\b([^>]*?)/>`)

func expandSelfClosing(s string) string {
	return selfClosingRawTagRe.ReplaceAllString(s, "<$1$2></$1>")
}

// SanitizeHTML is the production content sanitizer: it walks the HTML token
// stream and keeps a v11 HtmlSanitizer-style safe allowlist, stripping
// script/style/iframe/object/embed elements, event handler attributes and
// javascript:/vbscript: URLs. It is a conservative subset (no full CSS/class
// policy) but prevents stored XSS while preserving the rich-text structure
// (p/img/a/table/list/heading) article bodies need.
func SanitizeHTML(s string) string {
	if s == "" {
		return ""
	}
	s = expandSelfClosing(s)
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			b.WriteString(html.EscapeString(string(z.Text())))
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			if !allowedTag(tag) {
				// A self-closing token (e.g. <iframe/>) has no matching end tag;
				// skip just this token. A non-void start tag needs depth tracking
				// to skip its nested content.
				if tt == html.SelfClosingTagToken || voidElements[tag] {
					continue
				}
				skipElement(z, tag)
				continue
			}
			b.WriteByte('<')
			b.WriteString(tag)
			if hasAttr {
				b.WriteString(renderAttrs(z))
			}
			if tt == html.SelfClosingTagToken {
				b.WriteString("/>")
			} else {
				b.WriteByte('>')
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if allowedTag(tag) {
				b.WriteString("</")
				b.WriteString(tag)
				b.WriteByte('>')
			}
		}
	}
}

// allowedTag reports whether the element is in the safe allowlist.
func allowedTag(tag string) bool {
	switch tag {
	case "p", "br", "hr", "div", "span", "b", "strong", "i", "em", "u", "s",
		"a", "img", "ul", "ol", "li", "table", "thead", "tbody", "tr", "td", "th",
		"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "code", "figure", "figcaption":
		return true
	default:
		return false
	}
}

// voidElements are self-closing HTML elements with no end tag; a disallowed
// void element is skipped as a single token (no depth tracking).
var voidElements = map[string]bool{
	"br": true, "hr": true, "img": true, "input": true, "meta": true,
	"link": true, "area": true, "base": true, "col": true, "embed": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// renderAttrs writes the sanitized attributes of the current start tag.
func renderAttrs(z *html.Tokenizer) string {
	var b strings.Builder
	for {
		key, val, more := z.TagAttr()
		k := string(key)
		if allowedAttr(k, string(val)) {
			b.WriteByte(' ')
			b.WriteString(k)
			b.WriteString(`="`)
			b.WriteString(html.EscapeString(string(val)))
			b.WriteByte('"')
		}
		if !more {
			return b.String()
		}
	}
}

// allowedAttr reports whether an attribute name/value pair is safe.
func allowedAttr(key, val string) bool {
	switch key {
	case "href", "src":
		return safeURL(val)
	case "alt", "title", "width", "height", "colspan", "rowspan", "class", "id", "rel", "target":
		return true
	default:
		return false
	}
}

// safeURL enforces the v11 URI whitelist (http/https/mac) and rejects control
// characters (which browsers decode to a scheme separator).
func safeURL(u string) bool {
	for _, r := range u {
		if r < 0x20 || r == 0x7F {
			return false
		}
	}
	lower := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mac:") ||
		strings.HasPrefix(lower, "/") ||
		lower == ""
}

// skipElement advances the tokenizer past an element (and any nested elements)
// that was disallowed.
func skipElement(z *html.Tokenizer, tag string) {
	depth := 1
	for depth > 0 {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			n, _ := z.TagName()
			if string(n) == tag && tt == html.StartTagToken {
				depth++
			}
		case html.EndTagToken:
			n, _ := z.TagName()
			if string(n) == tag {
				depth--
			}
		}
	}
}

// imgSrcRe matches one <img> tag's src attribute value (v11
// ContentProtocol::IMG_SRC — only the src attribute is rewritten).
var imgSrcRe = regexp.MustCompile(`(?is)<img[^>]*?src\s*=\s*["']([^"']*)["']`)

// imgSrcToMac converts `<protocol>:` image references inside `<img src>` to the
// stored `mac:` form (v11 ContentProtocol::imgSrcToMac), so stored content is
// protocol-agnostic and follows the site's current upload.protocol on output.
// Non-image URLs (e.g. <a href>) are left untouched.
func imgSrcToMac(html, protocol string) string {
	if html == "" || protocol == "" {
		return html
	}
	return imgSrcRe.ReplaceAllStringFunc(html, func(m string) string {
		parts := imgSrcRe.FindStringSubmatch(m)
		if len(parts) != 2 {
			return m
		}
		src := parts[1]
		converted := strings.ReplaceAll(src, protocol+":", "mac:")
		if converted == src {
			return m
		}
		return strings.Replace(m, src, converted, 1)
	})
}

// PurifyContent composes the v11 content write pipeline: sanitize then convert
// <img src> protocols to the stored `mac:` form (ArtService.php:600-601).
func PurifyContent(protocol string) func(string) string {
	return func(s string) string {
		return imgSrcToMac(SanitizeHTML(s), protocol)
	}
}
