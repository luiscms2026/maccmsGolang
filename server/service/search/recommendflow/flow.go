// Package recommendflow implements the D04 `GET /api/recommend` endpoint
// orchestration (04-search.md A5, V22983, TestD04 G06). It wires the three
// layers the sibling recommend package deliberately leaves to the integrator
// (recommend.go:16-18):
//
//  1. the per-IP fixed-window rate limit (v11 SocialRateLimiter, domain
//     "recommend", 60s / 30, fail-closed → 429 too_many_requests +
//     Retry-After);
//  2. the 300s read-through cache mounted on the vod/art/manga content
//     domains (v11 CacheKey: <domain>:v<ver>:_:recommend:[<mid>:]<scope>, so
//     a content bumpDomain('vod'|'art'|'manga') invalidates the entry);
//  3. the recommend compute — prefer_types Top-N for a member with a profile,
//     else the all-site quality-score popular fallback — reusing the
//     recommend package's exported primitives (ValidMid, ResolveLimit,
//     VisibleTopN) that recommend.Service.List itself is built from.
//
// The v11 order of operations is preserved exactly: an invalid mid is rejected
// 422 (recommend.ErrValidationFailed) BEFORE the rate-limit window is touched
// (a 422 must not consume quota), then the rate limit runs, then the cache,
// then the compute.
//
// Persistence is expressed through narrow boundaries so the integrator can
// plug real adapters without editing this package:
//
//   - recommend.Repository (content + user_profile, owned by the recommend
//     package);
//   - Cache (the 300s Valkey cache, go-redis adapter in redis.go);
//   - Version (the domain cache-version read, v11 CacheKey::currentVersion);
//   - Limiter (the Valkey fixed-window counter, go-redis adapter in redis.go).
//
// Tests run against in-memory stand-ins; no database, cache or network is
// touched. The per-module public field mapping (v11 formatItem: vod
// year/area/duration, art/manga author, manga serial), the ClientIp bucket
// computation and the HTTP status mapping (422/429 envelope) are the
// integrator's job.
package recommendflow

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
)

// CacheTTL is the v11 RecommendService::CACHE_TTL (300s): the recommend cache
// lifetime on top of the content-domain versioning (a bumpDomain invalidates
// earlier than this TTL).
const CacheTTL = 300 * time.Second

// DomainForMid returns the cache-version domain for a mid, mirroring v11
// RecommendService::cacheKeyFor: vod for 1, art for 2, manga for 12. It is the
// domain whose bumpDomain invalidates the recommend cache for that module.
func DomainForMid(mid int) string {
	switch mid {
	case recommend.MIDArt:
		return "art"
	case recommend.MIDManga:
		return "manga"
	default:
		return "vod"
	}
}

// Cache is the read-through cache boundary (v11 CacheKey::get/put). Get
// reports whether the key was present; a read failure is reported as a miss
// (found=false, non-nil err) so the orchestrator degrades to a direct compute
// (v11 "未命中→查库"). Set is best-effort: the orchestrator ignores its error
// so a cache write failure never blocks the already-computed response (v11
// put() "写失败静默放弃").
type Cache interface {
	Get(ctx context.Context, key string) (items []recommend.Item, found bool, err error)
	Set(ctx context.Context, key string, items []recommend.Item, ttl time.Duration) error
}

// Version reads the current cache version of a content domain (v11
// CacheKey::currentVersion). A read failure must be treated as the safe
// baseline 1 by the orchestrator, so a Valkey outage degrades to "direct
// compute" rather than a 500 (the version read path never writes back).
type Version interface {
	Version(ctx context.Context, domain string) (int64, error)
}

// Limiter is the per-IP rate-limit boundary (v11 SocialRateLimiter::assert).
// Assert returns nil to allow, or a *RateError (too_many_requests +
// Retry-After) when the IP has exceeded the quota or when the limiter store is
// unavailable (fail-closed, v11 SocialRateLimiter semantics).
type Limiter interface {
	Assert(ctx context.Context, ipBucket string) error
}

// Orchestrator wires the recommend slice into the v11 /api/recommend flow:
// validate mid → rate limit → cache → compute. It owns no state that outlives
// a request beyond the injected boundaries.
type Orchestrator struct {
	repo    recommend.Repository
	cache   Cache
	limiter Limiter
	version Version
	ttl     time.Duration
}

// Option configures an Orchestrator.
type Option func(*Orchestrator)

// WithTTL overrides the cache TTL (default CacheTTL). Tests use it to pin a
// deterministic value; the integrator may use it to follow a future config.
func WithTTL(ttl time.Duration) Option {
	return func(o *Orchestrator) { o.ttl = ttl }
}

// New returns an Orchestrator over the given boundaries. A nil cache/version
// degrades to "always compute, never cache" (a missing cache must not 500); a
// nil limiter passes every request through (a missing limiter must not block
// the read path). repo is required: a nil repo is a wiring error and List will
// panic on the first repository read, exactly like recommend.Service over a nil
// repository.
func New(repo recommend.Repository, cache Cache, limiter Limiter, version Version, opts ...Option) *Orchestrator {
	o := &Orchestrator{
		repo:    repo,
		cache:   cache,
		limiter: limiter,
		version: version,
		ttl:     CacheTTL,
	}
	for _, opt := range opts {
		opt(o)
	}
	return o
}

// List returns the recommended items for mid, mirroring v11
// RecommendService::list(). ipBucket is the pre-normalized per-IP identity
// (v11 ClientIp::rateLimitBucket — the HTTP adapter computes it); mid is not
// part of the rate key. userID is nil for guests (always the popular
// fallback); limit is normalized in place (< 1 → 12, > 30 → 30).
//
// Error mapping (for the HTTP adapter):
//
//   - recommend.ErrValidationFailed ("validation_failed") for an invalid mid,
//     returned BEFORE any rate-limit accounting;
//   - *RateError ("too_many_requests" + Retry-After) when the rate limit trips
//     (or the limiter store is unavailable, fail-closed);
//   - the repository error otherwise (propagated unchanged).
func (o *Orchestrator) List(ctx context.Context, ipBucket string, userID *int64, limit, mid int) ([]recommend.Item, error) {
	// 1. mid validation first (422, no rate-limit accounting).
	if !recommend.ValidMid(mid) {
		return nil, recommend.ErrValidationFailed
	}

	// 2. rate limit (429, fail-closed).
	if o.limiter != nil {
		if err := o.limiter.Assert(ctx, ipBucket); err != nil {
			return nil, err
		}
	}

	// 3. normalize limit.
	limit = recommend.ResolveLimit(limit)

	// 4. prefer types drive both the cache scope and the personalized query.
	var prefer []int16
	if userID != nil {
		ids, err := o.repo.PreferTypeIDs(ctx, *userID)
		if err != nil {
			return nil, err
		}
		prefer = ids
	}

	domain := DomainForMid(mid)

	// 5. personalized path (cache + compute), with the popular fallback.
	if len(prefer) > 0 {
		items, err := o.fetchCached(ctx, domain, typesScope(mid, prefer, limit), func() ([]recommend.Item, error) {
			cands, err := o.repo.Candidates(ctx, mid, prefer)
			if err != nil {
				return nil, err
			}
			return recommend.VisibleTopN(cands, limit), nil
		})
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			return items, nil
		}
		// Preferred types produced no visible candidate: fall through to the
		// popular list (v11 list() fallback).
	}

	// 6. popular fallback (cache + compute).
	return o.fetchCached(ctx, domain, popularScope(mid, limit), func() ([]recommend.Item, error) {
		cands, err := o.repo.Candidates(ctx, mid, nil)
		if err != nil {
			return nil, err
		}
		return recommend.VisibleTopN(cands, limit), nil
	})
}

// fetchCached performs the v11 read-through cache for one scope: build the
// versioned key, return on a hit, otherwise compute and write back (best
// effort). A version read failure falls back to the safe baseline 1; a cache
// read failure degrades to a miss and a direct compute.
func (o *Orchestrator) fetchCached(ctx context.Context, domain, scope string, compute func() ([]recommend.Item, error)) ([]recommend.Item, error) {
	key := cacheKey(domain, o.currentVersion(ctx, domain), scope)

	if o.cache != nil {
		if items, found, err := o.cache.Get(ctx, key); err == nil && found {
			return items, nil
		}
	}

	items, err := compute()
	if err != nil {
		return nil, err
	}

	if o.cache != nil {
		_ = o.cache.Set(ctx, key, items, o.ttl)
	}
	return items, nil
}

// currentVersion reads the domain cache version, returning the safe baseline 1
// on a nil Version or a read failure (v11 CacheKey::currentVersion degrade).
func (o *Orchestrator) currentVersion(ctx context.Context, domain string) int64 {
	if o.version == nil {
		return 1
	}
	ver, err := o.version.Version(ctx, domain)
	if err != nil || ver < 1 {
		return 1
	}
	return ver
}

// cacheKey builds the versioned cache key (v11 CacheKey::make): <domain>:v<ver>:_:<scope>.
func cacheKey(domain string, ver int64, scope string) string {
	return fmt.Sprintf("%s:v%d:_:%s", domain, ver, scope)
}

// scopePrefix mirrors v11 RecommendService::cacheScope: "recommend:" for vod,
// "recommend:<mid>:" for art/manga (the extra component keeps the keys
// distinct per module while mid=1 keeps the pre-upgrade string).
func scopePrefix(mid int) string {
	if mid == recommend.MIDVod {
		return "recommend:"
	}
	return "recommend:" + strconv.Itoa(mid) + ":"
}

// popularScope mirrors v11 fetchPopular's cache scope: "recommend:popular:<limit>"
// (vod) or "recommend:<mid>:popular:<limit>" (art/manga).
func popularScope(mid, limit int) string {
	return scopePrefix(mid) + "popular:" + strconv.Itoa(limit)
}

// typesScope mirrors v11 fetchByTypeIds' cache scope: "recommend:types:<md5(sorted)>:<limit>"
// (vod) or "recommend:<mid>:types:<md5(sorted)>:<limit>" (art/manga).
func typesScope(mid int, prefer []int16, limit int) string {
	return scopePrefix(mid) + "types:" + md5TypeIDs(prefer) + ":" + strconv.Itoa(limit)
}

// md5TypeIDs mirrors v11 md5(implode(',', sorted typeIds)): the preference
// type-id list sorted ascending, joined by commas, then md5-hexed (32 lowercase
// chars). Sorting makes the cache key order-insensitive, exactly like v11's
// `sort($keyIds)`.
func md5TypeIDs(ids []int16) string {
	sorted := append([]int16(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	parts := make([]string, len(sorted))
	for i, id := range sorted {
		parts[i] = strconv.FormatInt(int64(id), 10)
	}
	sum := md5.Sum([]byte(strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:])
}
