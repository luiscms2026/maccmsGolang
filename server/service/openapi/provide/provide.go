// Package provide implements the D17 「对外供应编排」 slice: the orchestration
// behind `GET /api/provide/:type` and `GET /openapi/v1/provide/:type`
// (17-open.md §A6/§C/§G5; v11 app/common/service/provide/ProvideService.php +
// app/api/controller/Provide.php + app/openapi/controller/Provide.php).
//
// It is an orchestration, not a copy of the supply query/filter rules: every
// query, filter, sort and visibility decision is delegated to the already-
// delivered public read models — service/vod/public for vod and
// service/catalog/publicapi for art/manga (via the content.Controller dispatch,
// the same single dispatch the Content endpoint uses). This package only owns:
//
//   - the :type → mid mapping (vod=1 / art=2 / manga=12; anything else is a
//     uniform 404 not_found, the Go-side fix for the v11 InvalidArgumentException
//     escaping as 500, see 17-open.md §H);
//   - the enabled_<t> switch (off → 403 provide_disabled);
//   - the site-level `?key=` token gate: auth_<t> on and token_<t> empty or a
//     hash_equals (constant time) mismatch → 401 unauthenticated;
//   - the per-(type, client-ip) fixed-window rate limit (fail-closed → 429);
//   - the response cache in the vod/art/manga content domain, keyed by the
//     query + language, TTL cache_minutes_<t> (default 5 minutes; <=0 no cache).
//
// Query boundary: the v10 supply-protocol query params (ac/t/h/ids/wd/pg/
// pagesize) are deliberately not modelled here — re-implementing them would
// duplicate the v11 query/filter rules this slice must not copy. The list is
// built by the read models, which accept their own query contract
// (page/per_page/type_id/letter/level/wd/order/sort for vod and art/manga) and
// reject unknown keys with 422; an unknown key is therefore the read model's
// 422, never a supply-specific rule.
//
// The /openapi/v1 variant stacks the application-level HMAC + scope(content:read)
// + quota on top of the site-level gates; that composition lives in openapi.go
// and reuses service/openapi/auth and service/openapi/quota.
//
// Everything the pipeline cannot decide in-process is injected through small
// interfaces (Config, Lister, Cache, RateLimiter), so the integrator can wire
// the real ConfigService, the content.Controller read dispatch, the domain
// CacheKey store and the Valkey rate limiter without touching this package.
// Tests use in-memory doubles with synthetic values only (组件不等于整站).
package provide

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"time"
)

// DefaultCacheMinutes is the supply response-cache TTL when cache_minutes_<t>
// is absent from the config (17-open.md §E: "TTL cache_minutes_<t>（默认 5
// 分钟）"). It matches the v11 ConfigService schema default (ConfigService.php
// :924-926). An explicit cache_minutes_<t> <= 0 disables caching instead.
const DefaultCacheMinutes = 5

// Service is the supply orchestration. It is immutable after construction and
// safe for concurrent use as long as the injected dependencies are.
type Service struct {
	cfg     Config
	lister  Lister
	cache   Cache
	limiter RateLimiter
}

// Deps is the injectable dependency bundle for New.
type Deps struct {
	Config  Config      // optional (nil → disabled, 403)
	Lister  Lister      // required
	Cache   Cache       // optional (nil disables the response cache)
	Limiter RateLimiter // optional (nil disables rate limiting)
}

// New returns a Service over the given dependencies. Lister is required (nil
// panics: a controller without the read-model dispatch is a wiring error,
// refused at startup). Config/Cache/Limiter may be nil with the fallbacks
// documented on their interfaces.
func New(d Deps) *Service {
	if d.Lister == nil {
		panic("openapi/provide: nil lister (the read-model dispatch must be wired)")
	}
	return &Service{
		cfg:     d.Config,
		lister:  d.Lister,
		cache:   d.Cache,
		limiter: d.Limiter,
	}
}

// Query runs the site-level orchestration shared by /api/provide/:type and the
// inner path of /openapi/v1/provide/:type, in the v11 order:
//
//	type mapping (404) → enabled_<t> (403) → site token (401) → rate limit (429)
//	→ list via the read models, with the domain response cache.
//
// The application-level HMAC + scope + quota for the openapi variant is layered
// on top by OpenAPI.Query.
func (s *Service) Query(ctx context.Context, req Request) (*Response, error) {
	if _, ok := midFor(req.Type); !ok {
		return nil, ErrNotFound
	}

	if !s.enabled(req.Type) {
		return nil, ErrProvideDisabled
	}
	if err := s.assertAuthorized(req.Type, req.Key); err != nil {
		return nil, err
	}
	if err := s.assertRateLimit(ctx, req.Type, req.ClientIP); err != nil {
		return nil, err
	}

	return s.listWithCache(ctx, req)
}

// midFor maps a route :type to its content mid (v11 ProvideService::MID: vod=1
// / art=2 / manga=12). The mid value is the v11 semantic key; the dispatch
// itself is by type string through the Lister, so the mid only drives the
// legality check. Unknown types yield ok=false → uniform 404 (17-open.md §H).
func midFor(t string) (int, bool) {
	switch t {
	case "vod":
		return 1, true
	case "art":
		return 2, true
	case "manga":
		return 12, true
	default:
		return 0, false
	}
}

// enabled reads enabled_<t>. A nil Config is disabled (fail-closed 403), the
// same as the v11 empty-config falsy check.
func (s *Service) enabled(t string) bool {
	if s.cfg == nil {
		return false
	}
	return s.cfg.Enabled(t)
}

// assertAuthorized implements v11 ProvideService::assertAuthorized: when
// auth_<t> is off the gate is skipped; when on, an empty configured token never
// matches (the hash_equals("", key) trap is explicit) and the comparison is
// constant-time (crypto/subtle).
func (s *Service) assertAuthorized(t, providedKey string) error {
	if s.cfg != nil && !s.cfg.AuthRequired(t) {
		return nil
	}
	var token string
	if s.cfg != nil {
		token = s.cfg.Token(t)
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(providedKey)) != 1 {
		return ErrUnauthenticated
	}
	return nil
}

// assertRateLimit consumes the per-(type, client-ip) bucket. Fail-closed: any
// limiter error (over limit or backend unavailable) maps to too_many_requests.
func (s *Service) assertRateLimit(ctx context.Context, t, clientIP string) error {
	if s.limiter == nil {
		return nil
	}
	if err := s.limiter.Assert(ctx, t, clientIP); err != nil {
		return ErrTooManyRequests
	}
	return nil
}

// cacheMinutes resolves the response-cache TTL in minutes. An absent
// cache_minutes_<t> key (or a nil Config) falls back to DefaultCacheMinutes (5);
// an explicit value <= 0 disables caching (v11 "0 不缓存").
func (s *Service) cacheMinutes(t string) int {
	if s.cfg == nil {
		return DefaultCacheMinutes
	}
	minutes, ok := s.cfg.CacheMinutes(t)
	if !ok {
		return DefaultCacheMinutes
	}
	return minutes
}

// listWithCache builds the list, reading/writing the domain response cache when
// a cache is wired and the TTL is positive. A cache read failure degrades to a
// miss (read-through); a cache write failure is fire-and-forget (never fails the
// response). A corrupt cached payload degrades to a rebuild rather than an error.
func (s *Service) listWithCache(ctx context.Context, req Request) (*Response, error) {
	minutes := s.cacheMinutes(req.Type)
	if s.cache == nil || minutes <= 0 {
		return s.build(ctx, req)
	}

	domain := req.Type
	key := cacheKeyFor(req.Type, req.Lang, req.DefaultLang, req.Query)

	if payload, hit, err := s.cache.Get(ctx, domain, key); err == nil && hit {
		var resp Response
		if json.Unmarshal(payload, &resp) == nil {
			return &resp, nil
		}
		// corrupt payload → treat as a miss and rebuild below
	}

	resp, err := s.build(ctx, req)
	if err != nil {
		return nil, err
	}
	if payload, err := json.Marshal(resp); err == nil {
		_ = s.cache.Set(ctx, domain, key, payload, time.Duration(minutes)*time.Minute)
	}
	return resp, nil
}

// build delegates the list to the read-model dispatch and projects the result
// onto the supply envelope {items, total, page, per_page}.
func (s *Service) build(ctx context.Context, req Request) (*Response, error) {
	lr, err := s.lister.Index(ctx, req.Type, req.Lang, req.DefaultLang, req.Query)
	if err != nil {
		return nil, err
	}
	return &Response{
		Items:   lr.Items,
		Total:   lr.Pagination.Total,
		Page:    lr.Pagination.Page,
		PerPage: lr.Pagination.PerPage,
	}, nil
}

// cacheKeyFor derives the cache key for one query within a content domain. The
// key is the SHA-256 of a canonical JSON document over (type, lang, default_lang,
// query) — json.Marshal sorts map keys, so key ordering is irrelevant. The type
// is included even though it is also the domain, for explicitness; the site token
// (req.Key) is deliberately absent so distinct tokens share one cache entry.
//
// json.Marshal of map[string]any only fails for non-serializable values (chan/
// func/complex), which an HTTP adapter never produces (query values are scalars),
// so the error is ignored — a failure would merely yield an empty document hash.
func cacheKeyFor(typ, lang, defaultLang string, query map[string]any) string {
	payload, _ := json.Marshal(map[string]any{
		"type":         typ,
		"lang":         lang,
		"default_lang": defaultLang,
		"query":        query,
	})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
