// Package cachepolicy implements the D05 page-cache policy slice: the TTL
// rules and the preview/login bypass rules that decide how the SSR page-cache
// gate (v11 PageCacheGate) treats a single request.
//
// It is deliberately a pure, self-contained policy package: it carries no
// database, Valkey, config-store or HTTP dependency, so it is safe to reuse
// from both the SSR rendering pipeline and the (future) PageCacheService
// adapter. Persistence and the six-dimension cache key belong to the sibling
// pagekey / cache service packages; this package only answers two questions:
//
//  1. what TTL applies to a page (cache.md §4: ttlFor + the 660-second
//     read-write-separation ceiling);
//  2. whether a request bypasses the cache and whether it may write to the
//     shared cache (cache.md §2 conditions 1, 5 and the §6 shared flag).
//
// The rules mirror v11's PageCacheService::ttlFor() (PageCacheService.php:
// 272-285, 320-323) and PageCacheGate::remember() (PageCacheGate.php:104-198).
// The remaining bypass conditions of the gate (ajax_* fragments, htmx
// requests, a missing domain context, and order=rnd) are out of this slice and
// belong to the gate/request package that consumes this policy.
package cachepolicy

// PageType enumerates the page categories that participate in page caching,
// mirroring v11's ttlFor() switch input (cache.md §4). The literal values are
// the page types the gate passes in.
type PageType string

const (
	// PageHome is the site home page.
	PageHome PageType = "home"
	// PageDetail is a single content detail page (vod/art/...).
	PageDetail PageType = "detail"
	// PageCategory is a category/list page.
	PageCategory PageType = "category"
	// PageMap is the HTML map page. v11's /map controller actually passes
	// pageType "category" at the call site (05-ssr.md A5), so a literal
	// "map" value follows the unknown-page-type fallback below; the constant
	// exists to make that contract explicit.
	PageMap PageType = "map"
)

// TTL bounds and defaults mirroring v11 ConfigService page_cache scope
// (ConfigService.php:2665-2671) and ReadWritePolicy::capCacheTtl.
const (
	// DefaultTTLSeconds is the v11 default for ttl_home/ttl_detail/ttl_category.
	DefaultTTLSeconds = 3600
	// MinTTLSeconds and MaxTTLSeconds bound every configured TTL value.
	MinTTLSeconds = 1
	MaxTTLSeconds = 86400
	// ReadWriteCapTTLSeconds is the TTL ceiling applied when database
	// read-write separation is enabled (ReadWritePolicy::capCacheTtl = 660).
	ReadWriteCapTTLSeconds = 660
)

// Config captures the page_cache configuration slice relevant to the TTL and
// preview/login bypass rules. It is the only input to New.
type Config struct {
	// Enabled mirrors page_cache.enabled (default false).
	Enabled bool
	// DisableForAuthenticated mirrors page_cache.disable_for_authenticated.
	// nil means "use the safe default" (true): authenticated requests are
	// never written to the shared cache. Set to false explicitly to opt into
	// shared caching of authenticated responses, which is only safe for routes
	// verified to render no personalised data (cache.md §6).
	DisableForAuthenticated *bool
	// TTLHome, TTLDetail and TTLCategory mirror ttl_home/ttl_detail/ttl_category.
	// A zero value means "not configured" and resolves to DefaultTTLSeconds,
	// mirroring v11 config->get(key, 3600).
	TTLHome     int
	TTLDetail   int
	TTLCategory int
	// ReadWriteSplit mirrors database read-write separation. When true the
	// effective TTL is capped at ReadWriteCapTTLSeconds (660).
	ReadWriteSplit bool
}

// Policy is an immutable, validated snapshot of a cache policy. It is a small
// value type and safe to copy and use concurrently.
type Policy struct {
	enabled                 bool
	disableForAuthenticated bool
	ttlHome                 int
	ttlDetail               int
	ttlCategory             int
	readWriteSplit          bool
}

// New resolves Config into a Policy, applying the documented defaults and
// bounds: each TTL defaults to 3600 when zero and is clamped to
// [MinTTLSeconds, MaxTTLSeconds]; DisableForAuthenticated defaults to true
// (the v11 safety baseline).
func New(cfg Config) Policy {
	disable := true
	if cfg.DisableForAuthenticated != nil {
		disable = *cfg.DisableForAuthenticated
	}
	return Policy{
		enabled:                 cfg.Enabled,
		disableForAuthenticated: disable,
		ttlHome:                 normalizeTTL(cfg.TTLHome),
		ttlDetail:               normalizeTTL(cfg.TTLDetail),
		ttlCategory:             normalizeTTL(cfg.TTLCategory),
		readWriteSplit:          cfg.ReadWriteSplit,
	}
}

// normalizeTTL applies the v11 config default and bounds: zero (unconfigured)
// becomes DefaultTTLSeconds, then the value is clamped to
// [MinTTLSeconds, MaxTTLSeconds].
func normalizeTTL(v int) int {
	if v == 0 {
		v = DefaultTTLSeconds
	}
	if v < MinTTLSeconds {
		return MinTTLSeconds
	}
	if v > MaxTTLSeconds {
		return MaxTTLSeconds
	}
	return v
}

// TTLFor returns the effective cache TTL in seconds for a page type, mirroring
// v11 PageCacheService::ttlFor(): home→TTLHome, category→TTLCategory, and any
// other page type (detail, map, unknown)→TTLDetail. When read-write separation
// is enabled the result is additionally capped at ReadWriteCapTTLSeconds.
func (p Policy) TTLFor(t PageType) int {
	var raw int
	switch t {
	case PageHome:
		raw = p.ttlHome
	case PageCategory:
		raw = p.ttlCategory
	default:
		raw = p.ttlDetail
	}
	if p.readWriteSplit && raw > ReadWriteCapTTLSeconds {
		raw = ReadWriteCapTTLSeconds
	}
	return raw
}
