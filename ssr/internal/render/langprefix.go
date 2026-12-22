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

// linkAttrRe matches the URL-bearing attributes that LangPrefixedLinks rewrites:
// href, data-*-url/href/link, and GET form action. `<link>` (canonical/hreflang)
// is excluded because it already carries per-language canonical addresses.
var linkAttrRe = regexp.MustCompile(`(?i)(\s(?:href|action|data-[a-z0-9-]*(?:url|href|link)[a-z0-9-]*)\s*=\s*)(["'])([^"'\s<>]*)`)

// langPrefixLinks applies v11 LangPrefixedLinks::apply to the rendered HTML:
// when lang is a non-default language, internal href/action/data-* URLs get the
// `/{lang}` prefix so a /en/... page keeps linking to /en/... rather than
// falling back to the default language. The default language (or no language)
// is a byte-for-byte no-op.
func langPrefixLinks(html, lang string) string {
	if lang == "" || lang == "zh-Hans" {
		return html
	}
	return linkAttrRe.ReplaceAllStringFunc(html, func(m string) string {
		parts := linkAttrRe.FindStringSubmatch(m)
		if len(parts) != 4 {
			return m
		}
		url := parts[3]
		prefixed := prefixPath(url, lang)
		if prefixed == url {
			return m
		}
		return parts[1] + parts[2] + prefixed + parts[2]
	})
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
