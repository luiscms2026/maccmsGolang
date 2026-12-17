package pwa

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
)

// ETag returns the strong entity tag for a body: a quoted lowercase hex
// sha1 digest, `"` + sha1(body) + `"` (v11 Pwa::cached's default etag).
func ETag(body []byte) string {
	return `"` + sha1HexBytes(body) + `"`
}

// IfNoneMatchHits implements the RFC 9110 §8.8.3.2 weak comparison used by
// v11 Pwa::ifNoneMatchHits(): the header is trimmed, `*` always matches, and
// each comma-separated candidate matches the etag after stripping a `W/`
// prefix. A candidate `W/"abc"` therefore matches the strong `"abc"` etag.
func IfNoneMatchHits(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "*" {
		return true
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

// sha1Hex returns the lowercase hex sha1 of s (used for the service worker
// cache version derivation).
func sha1Hex(s string) string {
	return sha1HexBytes([]byte(s))
}

func sha1HexBytes(b []byte) string {
	sum := sha1.Sum(b)
	return hex.EncodeToString(sum[:])
}
