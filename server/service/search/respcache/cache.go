package respcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommendflow"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/service"
	"github.com/redis/go-redis/v9"
)

// DefaultDomain is the cache domain whose version slots into the search
// response-cache key (v11 CacheKey::make('search', …) → currentVersion('search')).
const DefaultDomain = "search"

// Logger is the minimal logging boundary. The adapter logs a Valkey read/write
// or version-read failure and never surfaces it to the caller (v11 CacheKey
// get/put/currentVersion Log::warning).
type Logger interface {
	Errorf(format string, args ...any)
}

// RedisCache adapts a go-redis client to service.ResponseCache (the D04 search
// response cache). It is the production Valkey wiring for the first-level cache
// of TestD04/G03: the integrator constructs it over the shared client (e.g.
// global.GVA_REDIS) with the project/environment/site key prefix and a shared
// recommendflow.RedisVersion reader, then injects it as service.Deps.Cache.
type RedisCache struct {
	client  redis.UniversalClient
	prefix  string
	version recommendflow.Version
	domain  string
	logger  Logger
}

// Compile-time proof of the service.ResponseCache contract.
var _ service.ResponseCache = (*RedisCache)(nil)

// Option configures a RedisCache.
type Option func(*RedisCache)

// WithDomain overrides the cache domain (default DefaultDomain="search"). The
// domain is the key segment before the v<ver> slot and the cachever:<domain>
// counter the version reader reads.
func WithDomain(domain string) Option {
	return func(r *RedisCache) {
		if domain != "" {
			r.domain = domain
		}
	}
}

// New returns a RedisCache over client. prefix is prepended to every key (the
// project/environment/site namespace) and must match the version reader's
// prefix so both read/write the same Valkey namespace. A nil version degrades
// to the safe baseline 1 (no versioning); a nil logger is replaced with a no-op
// logger so a mis-wired cache cannot panic.
func New(client redis.UniversalClient, prefix string, version recommendflow.Version, logger Logger, opts ...Option) *RedisCache {
	r := &RedisCache{
		client:  client,
		prefix:  prefix,
		version: version,
		domain:  DefaultDomain,
		logger:  logger,
	}
	if r.logger == nil {
		r.logger = nopLogger{}
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Get implements service.ResponseCache: it reads the versioned key and returns
// the raw payload. A missing key (redis.Nil) and any Valkey failure both report
// found=false with a nil error, so the orchestrator degrades to the MySQL
// recompute (v11 "读失败按未命中处理"). The failure is logged, never returned.
func (r *RedisCache) Get(ctx context.Context, key string) ([]byte, bool, error) {
	finalKey := r.finalKey(ctx, key)
	b, err := r.client.Get(ctx, finalKey).Bytes()
	if err != nil {
		if !isNil(err) {
			r.logger.Errorf("search response cache read failed key=%s: %v", finalKey, err)
		}
		return nil, false, nil
	}
	return b, true, nil
}

// Set implements service.ResponseCache: it stores the raw payload under the
// versioned key for ttl. A Valkey failure is logged and silently abandoned
// (v11 "写失败静默放弃，不阻断响应"); it never returns an error.
func (r *RedisCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	finalKey := r.finalKey(ctx, key)
	if err := r.client.Set(ctx, finalKey, value, ttl).Err(); err != nil {
		r.logger.Errorf("search response cache write failed key=%s: %v", finalKey, err)
	}
	return nil
}

// finalKey builds the versioned cache key from the orchestrator's version-less
// key "<domain>:<rest>" (service.responseCacheKey's "search:<lang>:index:<sha>"):
//
//	<prefix><domain>:v<ver>:<rest>:cv<contentHash>
//
// (v11 CacheKey::make plus the #1698 content-domain version suffix). The search
// domain version is read from cachever:<domain>; the content-domain versions are
// read from cachever:<vod|art|manga|topic|actor|role|website> and folded into a
// sha256 suffix so a bumpDomain on any of them changes the key.
func (r *RedisCache) finalKey(ctx context.Context, key string) string {
	return r.prefix + versionedKey(r.domain, r.readVersion(ctx, r.domain), key) + contentVersionSuffix(r.contentVersions(ctx))
}

// readVersion reads one cache domain's version counter, folding any failure or
// non-positive value into the safe baseline 1 (v11 CacheKey::currentVersion
// degrade; the read path never writes back).
func (r *RedisCache) readVersion(ctx context.Context, domain string) int64 {
	if r.version == nil {
		return 1
	}
	ver, err := r.version.Version(ctx, domain)
	if err != nil {
		r.logger.Errorf("search response cache version read failed domain=%s: %v", domain, err)
	}
	return resolveVersion(ver, err)
}

// contentVersions reads the seven searchable content-domain cache versions
// (v11 SearchService::MODULES / issue #1698 versions($modules)). Each read
// degrades to the safe baseline 1 on failure, so a Valkey outage yields the
// deterministic baseline map and the subsequent Get/Set still fails silently.
func (r *RedisCache) contentVersions(ctx context.Context) map[string]int64 {
	versions := make(map[string]int64, len(rebuild.Modules))
	for _, domain := range rebuild.Modules {
		versions[domain] = r.readVersion(ctx, domain)
	}
	return versions
}

// versionedKey returns the versioned form of the orchestrator's version-less
// key (v11 CacheKey::make): "<domain>:v<ver>:<rest>" from "<domain>:<rest>".
// The v<ver> segment is inserted right after the leading "<domain>:" segment;
// a key that does not start with the domain prefix is left unchanged after it.
func versionedKey(domain string, ver int64, key string) string {
	domainPrefix := domain + ":"
	return domainPrefix + "v" + strconv.FormatInt(ver, 10) + ":" + strings.TrimPrefix(key, domainPrefix)
}

// contentVersionSuffix returns the key suffix derived from the content-domain
// versions (v11 #1698 versions($modules) folded into cacheRest's sha256). It is
// the sha256 of the canonical "domain=ver" list (domains sorted
// alphabetically), prefixed by ":cv" so a bumpDomain on any content domain
// changes the response-cache key and invalidates the entry.
func contentVersionSuffix(versions map[string]int64) string {
	keys := make([]string, 0, len(versions))
	for k := range versions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%d;", k, versions[k])
	}
	return ":cv" + sha256hex(b.String())
}

// resolveVersion folds a version read into the safe baseline (v11
// currentVersion degrade): any error or non-positive value reads as 1.
func resolveVersion(ver int64, err error) int64 {
	if err != nil || ver < 1 {
		return 1
	}
	return ver
}

// isNil reports whether err is go-redis's "key absent" sentinel (redis.Nil),
// including wrapped forms.
func isNil(err error) bool {
	return errors.Is(err, redis.Nil)
}

// sha256hex returns the hex-encoded sha256 of s.
func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// nopLogger is the nil-logger fallback.
type nopLogger struct{}

func (nopLogger) Errorf(string, ...any) {}
