package sites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/redis/go-redis/v9"
)

// ErrCacheMiss is returned by Cache.Get when the key does not exist. It lets
// the whitelist adapter distinguish "cache miss → reload" from "cache error →
// reload" (which share the same handling path) without conflating them with a
// decode failure.
var ErrCacheMiss = errors.New("sites: cache miss")

// Cache is the minimal Valkey surface the whitelist adapter needs. The
// production adapter is RedisCache (go-redis); tests use an in-memory fake.
type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	// SetNX sets key=value only if the key does not already exist.
	SetNX(ctx context.Context, key, value string) error
	// Incr atomically increments key and returns the new value.
	Incr(ctx context.Context, key string) (int64, error)
}

// WhitelistSource is the MySQL side of the whitelist: enabled domain rows in
// stored order. The GORM Store implements it (ListEnabledDomains).
type WhitelistSource interface {
	ListEnabledDomains(ctx context.Context) ([]Domain, error)
}

// domainResolveDomain is the cache-version domain (v11 CacheKey::bumpDomain('domain_resolve')).
const domainResolveDomain = "domain_resolve"

// defaultWhitelistTTL mirrors v11 DomainResolver::CACHE_TTL (300s).
const defaultWhitelistTTL = 300 * time.Second

// WhitelistCache is the production domains.WhitelistProvider + Invalidator
// adapter. It mirrors v11 DomainResolver::loadWhitelist()/invalidate():
//
//   - the whole enabled whitelist is cached under ONE versioned key
//     (domain_resolve:v<ver>:_:whitelist), never one key per requested Host
//     (anti cache-key inflation);
//   - a cache miss OR a Valkey failure degrades to a direct MySQL query
//     (status=1); a MySQL failure degrades to an empty whitelist — never a
//     hard error — so Resolve falls back to the main domain (v11 "退回主域");
//   - Invalidate bumps the cache version (SETNX 1 + INCR, v11 bumpDomain).
//     The SETNX establishes the baseline so the first INCR moves 1→2: a
//     missing version key is read as 1 by currentVersion, so a plain INCR
//     (missing → 1) would leave the post-bump version equal to the pre-bump
//     version and fail to invalidate the cached entry.
type WhitelistCache struct {
	cache  Cache
	source WhitelistSource
	prefix string
	ttl    time.Duration
}

// NewWhitelistCache returns a WhitelistCache. prefix is the global Valkey key
// prefix (v11's framework-level `cmsai:`); it may be empty. A nil cache means
// "no Valkey": every Whitelist call reloads from MySQL and Invalidate is a
// no-op returning nil.
func NewWhitelistCache(cache Cache, source WhitelistSource, prefix string) *WhitelistCache {
	return &WhitelistCache{cache: cache, source: source, prefix: prefix, ttl: defaultWhitelistTTL}
}

func (w *WhitelistCache) versionKey() string {
	return w.prefix + "cachever:" + domainResolveDomain
}

func (w *WhitelistCache) whitelistKey(ver int64) string {
	return w.prefix + fmt.Sprintf("%s:v%d:_:whitelist", domainResolveDomain, ver)
}

// Whitelist returns the enabled domain rows keyed by their normalized domain
// (the map key is authoritative), implementing domains.WhitelistProvider.
func (w *WhitelistCache) Whitelist(ctx context.Context) (map[string]seo.DomainRow, error) {
	ver := w.currentVersion(ctx)
	key := w.whitelistKey(ver)

	if w.cache != nil {
		if raw, err := w.cache.Get(ctx, key); err == nil {
			if wl, ok := decodeWhitelist(raw); ok {
				return wl, nil
			}
			// decode failure → treat as miss and reload below.
		}
	}

	rows, err := w.source.ListEnabledDomains(ctx)
	if err != nil {
		// v11: MySQL also down → behave as "no domains registered", i.e. the
		// resolve() main-domain fallback. Never a hard error.
		return map[string]seo.DomainRow{}, nil
	}
	wl := buildWhitelist(rows)

	if w.cache != nil {
		// Write-back is best effort (v11: "写回失败不影响本次返回结果").
		_ = w.cache.Set(ctx, key, encodeWhitelist(wl), w.ttl)
	}
	return wl, nil
}

// Invalidate bumps the whitelist cache version, implementing Invalidator. A
// failure is propagated (v11 bumpDomain is a write path that does not swallow
// errors). A nil cache is a no-op.
func (w *WhitelistCache) Invalidate(ctx context.Context) error {
	if w.cache == nil {
		return nil
	}
	if err := w.cache.SetNX(ctx, w.versionKey(), "1"); err != nil {
		return err
	}
	_, err := w.cache.Incr(ctx, w.versionKey())
	return err
}

// currentVersion reads the whitelist cache version, returning 1 when the key
// is missing or the read fails (v11 currentVersion safe fallback; a degraded
// read never writes back, so Valkey remains authoritative once it recovers).
func (w *WhitelistCache) currentVersion(ctx context.Context) int64 {
	if w.cache == nil {
		return 1
	}
	raw, err := w.cache.Get(ctx, w.versionKey())
	if err != nil {
		return 1
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 1
	}
	return v
}

// buildWhitelist maps DB rows to seo.DomainRow keyed by the normalized domain
// column (which is already normalized on write).
func buildWhitelist(rows []Domain) map[string]seo.DomainRow {
	out := make(map[string]seo.DomainRow, len(rows))
	for _, r := range rows {
		out[r.Domain] = seo.DomainRow{Domain: r.Domain, BindType: r.BindType, BindID: r.BindID}
	}
	return out
}

func encodeWhitelist(wl map[string]seo.DomainRow) string {
	b, _ := json.Marshal(wl)
	return string(b)
}

// decodeWhitelist deserializes a cached whitelist and applies v11's
// WHITELIST_ROW_SAFE_DEFAULTS: a missing bind_type defaults to site (the
// conservative value), a missing bind_id stays nil, and the `domain` field is
// forced to the map key (the key is authoritative even if the cached row
// carried a mismatched domain column).
func decodeWhitelist(raw string) (map[string]seo.DomainRow, bool) {
	var stored map[string]seo.DomainRow
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return nil, false
	}
	out := make(map[string]seo.DomainRow, len(stored))
	for k, r := range stored {
		if r.BindType == "" {
			r.BindType = seo.BindTypeSite
		}
		r.Domain = k
		out[k] = r
	}
	return out, true
}

// RedisCache adapts a go-redis UniversalClient (the Valkey client) to Cache.
// It is the production adapter; tests use an in-memory fake.
type RedisCache struct {
	client redis.UniversalClient
}

// NewRedisCache returns a Cache backed by a go-redis UniversalClient.
func NewRedisCache(client redis.UniversalClient) *RedisCache {
	return &RedisCache{client: client}
}

func (c *RedisCache) Get(ctx context.Context, key string) (string, error) {
	v, err := c.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrCacheMiss
	}
	return v, err
}

func (c *RedisCache) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return c.client.Set(ctx, key, value, ttl).Err()
}

func (c *RedisCache) SetNX(ctx context.Context, key, value string) error {
	// SetNX returning false (key already exists) is not an error for
	// bumpDomain's purposes: the following INCR still advances the version.
	_, err := c.client.SetNX(ctx, key, value, 0).Result()
	return err
}

func (c *RedisCache) Incr(ctx context.Context, key string) (int64, error) {
	return c.client.Incr(ctx, key).Result()
}
