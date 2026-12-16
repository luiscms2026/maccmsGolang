package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Key prefixes are fixed runtime-signal keys, deliberately not routed through
// the domain CacheKey scheme: the rate/dedupe counters' life is "one window /
// one dedupe interval", so they must not be invalidated with the content
// domain. The project/environment/site prefix is applied by the Store adapter
// (see redis.go), exactly like the singleflight package.
const (
	rateKeyPrefix   = "search-api-rate:"
	dedupeKeyPrefix = "search-api-dedupe:"
)

// identity builds the per-request identity: `u:<id>` for members, `ip:<bucket>`
// for guests (v11 SearchApiGuard::identity). A guest never mixes in a
// cookie/UA-derived visitor id — those are client-controlled and would let a
// caller rotate quota by changing them.
func identity(userID int64, ip string) string {
	if userID > 0 {
		return "u:" + strconv.FormatInt(userID, 10)
	}
	return "ip:" + rateLimitBucket(ip)
}

// rateKeyFor builds the fixed-window rate counter key (v11
// SearchApiGuard::rateKey): `search-api-rate:<sha256(identity)>:<windowBucket>`,
// where the bucket is the Unix second divided by the window, so the window is
// aligned to the epoch (fixed window, not sliding).
func rateKeyFor(id string, windowSec int, now time.Time) string {
	return rateKeyPrefix + sha256Hex(id) + ":" + strconv.FormatInt(now.Unix()/int64(windowSec), 10)
}

// dedupeKeyFor builds the same-parameter short-lock key (v11
// SearchApiGuard::dedupeKey): `search-api-dedupe:<sha256(identity|qs)>`, where
// qs is the URL-encoded, key-sorted query (lang/module/page/per_page/wd).
func dedupeKeyFor(id string, query map[string]string, lang string) string {
	parts := [][2]string{
		{"lang", lang},
		{"module", query["module"]},
		{"page", query["page"]},
		{"per_page", query["per_page"]},
		{"wd", query["wd"]},
	}
	return dedupeKeyPrefix + sha256Hex(id+"|"+httpBuildQuery(parts))
}

// sha256Hex returns the lowercase hex SHA-256 digest, mirroring PHP hash().
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// httpBuildQuery mirrors PHP http_build_query for a flat associative array:
// sort by key (ksort), then `urlencode(k)=urlencode(v)` joined by `&`.
func httpBuildQuery(parts [][2]string) string {
	sort.Slice(parts, func(i, j int) bool { return parts[i][0] < parts[j][0] })
	var sb strings.Builder
	for i, p := range parts {
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString(phpURLEncode(p[0]))
		sb.WriteByte('=')
		sb.WriteString(phpURLEncode(p[1]))
	}
	return sb.String()
}

// phpURLEncode mirrors PHP urlencode (RFC 1738): alphanumerics, `-`, `_`, `.`
// are kept; space becomes `+`; every other byte becomes `%XX` (uppercase hex).
func phpURLEncode(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			sb.WriteByte(c)
		case c == ' ':
			sb.WriteByte('+')
		default:
			fmt.Fprintf(&sb, "%%%02X", c)
		}
	}
	return sb.String()
}

// rateLimitBucket mirrors v11 ClientIp::rateLimitBucket: IPv4 (and illegal
// strings) are returned as-is (not aggregated); IPv4-mapped IPv6 is unmapped to
// its IPv4 form; other IPv6 is aggregated to its /64 prefix as `<16 hex>::/64`.
// It is only used to compute the guest rate-limit bucket, never stored.
func rateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		// Illegal address: returned as-is, mirroring inet_pton returning false.
		return ip
	}
	if addr.Is4() {
		// 4-byte IPv4: not aggregated.
		return ip
	}
	if addr.Is4In6() {
		// ::ffff:a.b.c.d: reduce to the IPv4 form so dual-stack clients share
		// the same bucket as their plain IPv4 representation.
		return addr.Unmap().String()
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}
