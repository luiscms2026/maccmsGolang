package render

import (
	"regexp"
	"strings"
)

// langSegments is the set of route first-segments that carry a `:lang/` prefix
// variant (v11 LangPrefixedLinks::SEGMENTS / route.php). Only internal links
// whose first segment is in this set (or the homepage `/`) are re-prefixed.
var langSegments = map[string]bool{
	"type": true, "vod": true, "play": true, "down": true, "art": true,
	"manga": true, "actor": true, "role": true, "topic": true, "website": true,
	"live": true, "label": true, "search": true, "gbook": true, "plot": true,
	"map": true, "comment": true, "ai-chat": true,
}

// tagRe matches one complete HTML tag (name + attributes + `>`). It is used to
// bound the attribute rewrite to inside tags only, so `<script>` string
// literals and `<link>` canonical/hreflang are never touched (v11
// LangPrefixedLinks::apply operates per-tag).
var tagRe = regexp.MustCompile(`<[a-zA-Z][a-zA-Z0-9-]*\b[^<>]*>`)

// attrRe matches one URL-bearing attribute value inside a tag: the attribute
// name and `=`, the opening quote, and the value (stops before the closing
// quote so the original closing quote is left in place — no double quote is
// emitted).
var attrRe = regexp.MustCompile(`(?i)(\s(?:href|action|data-[a-z0-9-]*(?:url|href|link)[a-z0-9-]*)\s*=\s*)(["'])(/[^"'\s<>]*)`)

// postFormRe detects `<form ... method="post">` so its `action` is NOT
// re-prefixed (v11 only rewrites GET form actions).
var postFormRe = regexp.MustCompile(`(?i)<form\b[^<>]*\smethod\s*=\s*["']?post`)

// langPrefixLinks applies v11 LangPrefixedLinks::apply to the rendered HTML:
// when lang is a non-default language, internal href/action/data-* URLs get the
// `/{lang}` prefix so a /en/... page keeps linking to /en/... rather than
// falling back to the default language. The default language (or no language)
// is a byte-for-byte no-op.
func langPrefixLinks(html, lang string) string {
	if lang == "" || lang == "zh-Hans" {
		return html
	}
	return tagRe.ReplaceAllStringFunc(html, func(tag string) string {
		name := strings.ToLower(tagName(tag))
		// <link> carries per-language canonical/hreflang; never rewrite.
		if name == "link" {
			return tag
		}
		// <script>/<style> are not markup; leave their string literals alone.
		if name == "script" || name == "style" {
			return tag
		}
		// A POST form's action must not be rewritten (v11: only GET forms).
		if name == "form" && postFormRe.MatchString(tag) {
			actionRe := regexp.MustCompile(`(?i)(\s(?:href|data-[a-z0-9-]*(?:url|href|link)[a-z0-9-]*)\s*=\s*)(["'])(/[^"'\s<>]*)`)
			return actionRe.ReplaceAllStringFunc(tag, func(m string) string {
				return rewriteAttr(m, lang, actionRe)
			})
		}
		return attrRe.ReplaceAllStringFunc(tag, func(m string) string {
			return rewriteAttr(m, lang, attrRe)
		})
	})
}

// rewriteAttr rewrites one matched attribute: prefix the URL value and keep the
// original closing quote (the regex stops before it).
func rewriteAttr(m, lang string, re *regexp.Regexp) string {
	parts := re.FindStringSubmatch(m)
	if len(parts) != 4 {
		return m
	}
	url := parts[3]
	prefixed := prefixPath(url, lang)
	if prefixed == url {
		return m
	}
	return parts[1] + parts[2] + prefixed
}

// tagName returns the lower-cased tag name of a matched tag (`<a href=...>` → "a").
func tagName(tag string) string {
	i := 1
	for i < len(tag) && tag[i] != ' ' && tag[i] != '\t' && tag[i] != '\n' && tag[i] != '\r' && tag[i] != '>' && tag[i] != '/' {
		i++
	}
	return tag[1:i]
}

// prefixPath re-prefixes one internal URL (v11 LangPrefixedLinks::path).
func prefixPath(url, lang string) string {
	if !strings.HasPrefix(url, "/") || strings.HasPrefix(url, "//") {
		return url
	}
	// Homepage (and its query/hash forms): /, /?..., /#... → /{lang}...
	if url == "/" || (len(url) > 1 && (url[1] == '?' || url[1] == '#')) {
		return "/" + lang + url[1:]
	}
	seg := firstSegment(url)
	if !langSegments[seg] {
		return url
	}
	return "/" + lang + url
}

func firstSegment(url string) string {
	t := strings.TrimPrefix(url, "/")
	if i := strings.IndexAny(t, "/?#"); i >= 0 {
		t = t[:i]
	}
	return t
}
