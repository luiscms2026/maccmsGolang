// Package rss implements the D05 RSS feed slice: the variant whitelist and the
// ":map directory → site" disambiguation rules from v11
// app/common/service/rss/RssFeedService.php.
//
// This package owns exactly two self-contained pieces and nothing else:
//
//   - the closed variant whitelist (`index|baidu|google|so|sogou|bing|sm`)
//     with its optional ".xml" suffix normalization and the `/rss` route
//     matcher (RssFeedService::VARIANTS / ::matchesPath);
//   - the :map directory → site resolution that turns a map segment into one
//     site id, or a 404 when the directory is malformed or matches zero / more
//     than one site (RssFeedService::mappedSite).
//
// The remaining RssFeedService::feed() concerns — siteId existence, canonical
// domain/scheme trust, content feeds (VodPublicService/ArtPublicService), URL
// building (UrlRuleService) and page-cache read-through — depend on domain
// services not yet present in the Go tree and are left for later wiring.
package rss

import (
	"regexp"
	"strings"
)

// Variants is the closed whitelist of RSS/search-engine feed variants
// (v11 RssFeedService::VARIANTS). Membership is checked after stripping an
// optional ".xml" suffix; any other variant is a 404.
var Variants = []string{"index", "baidu", "google", "so", "sogou", "bing", "sm"}

var variantsSet = buildVariantsSet()

func buildVariantsSet() map[string]struct{} {
	set := make(map[string]struct{}, len(Variants))
	for _, v := range Variants {
		set[v] = struct{}{}
	}
	return set
}

// variantXMLSuffix is the optional ".xml" suffix stripped before the whitelist
// lookup (v11 `str_ends_with($variant, '.xml') ? substr($variant, 0, -4) :
// $variant`).
const variantXMLSuffix = ".xml"

// matchesPathRe mirrors v11 RssFeedService::matchesPath()
// `~^/?(?:[A-Za-z-]+/)?rss(?:/|$)~D`: an optional leading slash, an optional
// `[A-Za-z-]+/` language prefix, the literal `rss`, then a slash or end.
var matchesPathRe = regexp.MustCompile(`^/?(?:[A-Za-z-]+/)?rss(?:/|$)`)

// NormalizeVariant strips a single trailing ".xml" suffix from a variant token
// (v11 RssFeedService::feed's first line). Matching is byte- and case-sensitive
// exactly like PHP's str_ends_with + substr, so "Index.xml" is *not* trimmed to
// "index".
func NormalizeVariant(variant string) string {
	return strings.TrimSuffix(variant, variantXMLSuffix)
}

// IsValidVariant reports whether variant is in the whitelist after ".xml"
// normalization. It reproduces v11's
// `in_array(str_ends_with(...) ? substr(...) : $variant, VARIANTS, true)`
// strict, case-sensitive membership.
func IsValidVariant(variant string) bool {
	_, ok := variantsSet[NormalizeVariant(variant)]
	return ok
}

// MatchesPath reports whether path is the RSS route. It mirrors
// v11 RssFeedService::matchesPath() and is used by the SSR router to decide
// whether a path belongs to the RSS handler at all (as opposed to a
// miss/fallback route).
func MatchesPath(path string) bool {
	return matchesPathRe.MatchString(path)
}
