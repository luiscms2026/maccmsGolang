package staticbuild

import (
	"regexp"
	"strings"
)

// Object-key naming for the optional static artifacts (v11
// app/common/service/seo/StaticObjectKeys.php). It shares the sibling sitemap
// package's premise — the domain in a key is always the normalized value the
// domain resolver produced ([a-z0-9.-]), safe to embed in a key path segment —
// plus one extra free-text segment the operator types in the admin UI:
// config.static.object_prefix. That value is NOT a whitelist-normalized system
// value, so it is character-checked here before it is embedded into a key
// (v11 normalizePrefix).
//
// The prefix normalization is defensive and one-shot: an invalid prefix (empty
// after trimming, a `..` / `.` segment, a leading/trailing or doubled slash,
// or any segment containing characters outside [A-Za-z0-9_-]) falls back to the
// default prefix `static` rather than refusing the whole build. Static artifacts
// are an optional capability; a bad prefix must not make `static:build` fail,
// it just must not be adopted.
const (
	// DefaultPrefix is v11 StaticObjectKeys::DEFAULT_PREFIX.
	DefaultPrefix = "static"
)

// segmentPattern is v11 StaticObjectKeys::SEGMENT_PATTERN: each `/`-split
// segment of the object_prefix must consist solely of letters, digits,
// underscore or hyphen. `.` and `..` do not match, so path traversal via the
// operator-supplied prefix is impossible by construction.
var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// normalizePrefix mirrors v11 StaticObjectKeys::normalizePrefix: trim leading/
// trailing slashes, split on `/`, and require every segment to match the
// whitelist; any violation (including an empty segment from `//` or a leading/
// trailing slash) falls back to DefaultPrefix. No "best-effort" escaping or
// truncation is performed.
func normalizePrefix(prefix string) string {
	trimmed := strings.Trim(prefix, "/")
	if trimmed == "" {
		return DefaultPrefix
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if !segmentPattern.MatchString(segment) {
			return DefaultPrefix
		}
	}
	return trimmed
}

// artifactKey returns the object-storage key of one artifact. id is the string
// form of the content id; the `home` scope uses the fixed id "index". The key
// uses the numeric primary key (not the `en` slug) so a slug rename never
// changes the artifact key and strands an orphan file (v11 StaticObjectKeys::
// artifactKey).
func artifactKey(prefix, domain, scope, id string) string {
	return normalizePrefix(prefix) + "/" + domain + "/" + scope + "/" + id + ".json"
}

// manifestKey returns the object-storage key of a scope's manifest.
func manifestKey(prefix, domain, scope string) string {
	return normalizePrefix(prefix) + "/" + domain + "/" + scope + "/manifest.json"
}
