// Package cachestore implements the D05 page-cache Valkey adapter: the four
// PageCacheService persistence operations that read and write the cache and
// its tag sets — Get, Put, InvalidateTag and PurgeAll. It is the Go
// equivalent of v11 app/common/service/PageCacheService.php lines 288-447
// (the read/write/invalidation half; the six-component key assembly lives in
// the sibling pagekey package and the TTL/bypass rules in cachepolicy).
//
// The package is a pure adapter: it holds no key-building, no TTL policy, no
// domain resolution and no HTTP dependency. It consumes the logical cache key
// produced by pagekey.BuildKey ("cmsai:page:{domain}|{lang}|{route}|{query}|auth{0|1}|tpl{pack}")
// and a tag name ("home", "content:vod:123", ...) and turns them into Valkey
// commands. Persistence goes through the narrow Client interface so the real
// go-redis client and test fakes are interchangeable.
//
// The three degrade semantics of v11 are reproduced exactly (cross-rules.md
// rule 9):
//
//   - Get read failure degrades to a miss (hit=false) so the gate re-renders
//     and still answers 200; a non-nil error is returned alongside the miss so
//     callers CAN distinguish a genuine miss (err == nil) from a degraded miss
//     (err != nil), but both mean "render".
//   - Put is fire-and-forget: Valkey failures (including tag registration) are
//     swallowed and only reported through the returned error being nil — it
//     never blocks the already-rendered response.
//   - InvalidateTag and PurgeAll are admin-triggered writes and return an
//     explicit error when Valkey is unreachable, so the caller knows the purge
//     did not take effect.
//
// PurgeAll scans the page-cache namespace with SCAN + DEL and never issues
// FLUSHDB/FLUSHALL (the Valkey instance is shared with other cache domains).
// The Client interface has no flush command, so this is enforced by the type
// system as well as by the loop below.
package cachestore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
	"github.com/redis/go-redis/v9"
)

// Constants mirroring v11 PageCacheService.php.
const (
	// TagPrefix is the v11 TAG_PREFIX: the member-set key for a tag's registered
	// keys is {storePrefix}cmsai:pagetag:{tag}.
	TagPrefix = "cmsai:pagetag:"

	// TagSetTTLBuffer is the extra lifetime added to a tag set beyond the page
	// TTL (v11 TAG_SET_TTL_BUFFER), so the set cannot expire before the page
	// keys it indexes.
	TagSetTTLBuffer = 60 * time.Second

	// DeleteChunkSize is v11 DELETE_CHUNK_SIZE: how many keys InvalidateTag
	// deletes per DEL round-trip (500).
	DeleteChunkSize = 500

	// ScanBatchSize is the SCAN count hint used by PurgeAll (v11 scan count 500).
	ScanBatchSize = 500
)

// ErrNotFound is returned by the Client.Get adapter when the key is absent
// (go-redis redis.Nil). The Service maps it to a genuine miss (hit=false,
// err=nil), never surfacing it to callers.
var ErrNotFound = errors.New("cachestore: key not found")

// Config is the page_cache slice relevant to the adapter's internal
// enabled/authenticated gates. It mirrors v11 ConfigService page_cache scope
// (enabled, disable_for_authenticated) plus the store-level key prefix.
type Config struct {
	// Enabled mirrors page_cache.enabled (default false): when false, Get
	// always misses and Put never writes, both without touching Valkey.
	Enabled bool
	// DisableForAuthenticated mirrors page_cache.disable_for_authenticated.
	// nil means the safe default (true): authenticated responses are never
	// written to the shared cache. Set to false explicitly to opt into shared
	// caching of authenticated responses, which is only safe for routes
	// verified to render no personalised data (cache.md §6).
	DisableForAuthenticated *bool
	// Prefix is the store-level physical key prefix prepended to every logical
	// key, tag-set key and purge scan pattern. It is the Go analogue of v11's
	// think cache store prefix (config/cache.php stores.redis.prefix). The
	// zero value ("") means physical keys equal logical keys; set a non-empty
	// prefix only to add an extra project/environment isolation layer on a
	// shared Valkey instance. It is applied uniformly, so cache keys, tag sets
	// and PurgeAll's scan pattern stay consistent.
	Prefix string
}

// Client is the minimal Valkey command surface the adapter needs, expressed in
// plain Go types so production adapters and test fakes both implement it.
// Deliberately absent: any flush/db command — PurgeAll cannot clear the whole
// instance by construction.
type Client interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	SAdd(ctx context.Context, key string, members ...string) error
	SMembers(ctx context.Context, key string) ([]string, error)
	TTL(ctx context.Context, key string) (time.Duration, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) (int64, error)
	Scan(ctx context.Context, cursor uint64, match string, count int64) (keys []string, next uint64, err error)
}

// Service is the page-cache Valkey adapter.
type Service struct {
	client                  Client
	enabled                 bool
	disableForAuthenticated bool
	prefix                  string
}

// New returns a Service over the given Client, resolving Config with the same
// defaults as v11 (disabled, disable_for_authenticated=true, empty prefix).
func New(client Client, cfg Config) *Service {
	disable := true
	if cfg.DisableForAuthenticated != nil {
		disable = *cfg.DisableForAuthenticated
	}
	return &Service{
		client:                  client,
		enabled:                 cfg.Enabled,
		disableForAuthenticated: disable,
		prefix:                  cfg.Prefix,
	}
}

// NewRedis returns a Service backed by a go-redis command surface (any
// *redis.Client, *redis.ClusterClient or redis.UniversalClient, which all
// implement redis.Cmdable).
func NewRedis(cmd redis.Cmdable, cfg Config) *Service {
	return New(redisAdapter{cmd: cmd}, cfg)
}

// Get reads the cached value for key. It never blocks the request path:
//
//   - cache disabled → miss (hit=false, err=nil), Valkey untouched;
//   - key absent → miss (hit=false, err=nil);
//   - hit → (value, true, nil);
//   - read failure → miss (hit=false, err!=nil) — the gate re-renders and
//     returns 200; the non-nil error only marks the miss as "degraded" so
//     callers can tell it apart from a genuine miss.
func (s *Service) Get(ctx context.Context, key string) (value string, hit bool, err error) {
	if !s.enabled {
		return "", false, nil
	}
	v, err := s.client.Get(ctx, s.physicalKey(key))
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("cachestore: get %q: %w", key, err)
	}
	return v, true, nil
}

// Put writes value under key and registers key in each tag's member set. It is
// fire-and-forget: a disabled cache, the authenticated write ban, or any
// Valkey failure all return nil (silently drop the write) — mirroring v11's
// put() that never throws and never blocks the already-rendered response.
//
// TTL resolution (page type mapping and the 660s read-write-separation cap)
// belongs to cachepolicy.TTLFor; the caller passes the resolved TTL here.
// ttl <= 0 means "no expiry" (v11 set without setex).
func (s *Service) Put(ctx context.Context, key, value string, tags []string, ttl time.Duration, authenticated bool) error {
	if !s.enabled {
		return nil
	}
	if authenticated && s.disableForAuthenticated {
		return nil
	}
	if err := s.client.Set(ctx, s.physicalKey(key), value, ttl); err != nil {
		return nil
	}
	for _, tag := range tags {
		if s.registerTag(ctx, key, tag, ttl) != nil {
			return nil
		}
	}
	return nil
}

// InvalidateTag deletes every key registered under tag, in chunks of
// DeleteChunkSize DELs, then deletes the tag set itself. It returns the number
// of page keys actually deleted. Unlike Get/Put, a Valkey failure is returned
// as an explicit error (the purge did not take effect and the caller must know).
func (s *Service) InvalidateTag(ctx context.Context, tag string) (int, error) {
	setKey := s.tagSetKey(tag)
	members, err := s.client.SMembers(ctx, setKey)
	if err != nil {
		return 0, fmt.Errorf("cachestore: invalidate tag %q: read members: %w", tag, err)
	}

	count := 0
	for start := 0; start < len(members); start += DeleteChunkSize {
		end := start + DeleteChunkSize
		if end > len(members) {
			end = len(members)
		}
		keys := make([]string, 0, end-start)
		for _, member := range members[start:end] {
			// Members are stored as logical keys (no store prefix); re-apply the
			// prefix before DEL, exactly as v11 re-prefixes via getCacheKey.
			keys = append(keys, s.physicalKey(member))
		}
		deleted, err := s.client.Del(ctx, keys...)
		if err != nil {
			return count, fmt.Errorf("cachestore: invalidate tag %q: del keys: %w", tag, err)
		}
		count += int(deleted)
	}

	if _, err := s.client.Del(ctx, setKey); err != nil {
		return count, fmt.Errorf("cachestore: invalidate tag %q: del tag set: %w", tag, err)
	}
	return count, nil
}

// PurgeAll removes every page-cache key by SCAN + DEL over the page-cache
// namespace, never FLUSHDB/FLUSHALL (the Valkey instance is shared with other
// cache domains). It returns the number of keys deleted; a failure is returned
// as an explicit error.
func (s *Service) PurgeAll(ctx context.Context) (int, error) {
	pattern := s.physicalKey(pagekey.KeyPrefix) + "*"

	count := 0
	var cursor uint64
	for {
		keys, next, err := s.client.Scan(ctx, cursor, pattern, ScanBatchSize)
		if err != nil {
			return count, fmt.Errorf("cachestore: purge all: scan: %w", err)
		}
		if len(keys) > 0 {
			deleted, err := s.client.Del(ctx, keys...)
			if err != nil {
				return count, fmt.Errorf("cachestore: purge all: del: %w", err)
			}
			count += int(deleted)
		}
		if next == 0 {
			return count, nil
		}
		cursor = next
	}
}

// registerTag adds the logical key to a tag's member set and extends the set's
// TTL, mirroring v11 PageCacheService::registerTags(). The set TTL is the page
// TTL plus TagSetTTLBuffer, and the EXPIRE only ever extends, never shortens:
// a tag set shared by keys of differing TTLs must outlive the longest of them
// or those keys drop out of event-driven invalidation (v11's documented
// rationale).
func (s *Service) registerTag(ctx context.Context, key, tag string, ttl time.Duration) error {
	setKey := s.tagSetKey(tag)
	if err := s.client.SAdd(ctx, setKey, key); err != nil {
		return err
	}

	desired := ttl + TagSetTTLBuffer
	current, err := s.client.TTL(ctx, setKey)
	if err != nil {
		return err
	}
	// go-redis reports -2ns (absent) / -1ns (no TTL) as negative durations;
	// both must be extended. A non-negative current TTL shorter than desired is
	// also extended; anything equal or longer is left untouched.
	if current < 0 || current < desired {
		if err := s.client.Expire(ctx, setKey, desired); err != nil {
			return err
		}
	}
	return nil
}

// physicalKey applies the store-level prefix to a logical key.
func (s *Service) physicalKey(key string) string {
	return s.prefix + key
}

// tagSetKey returns the physical Valkey key of a tag's member set.
func (s *Service) tagSetKey(tag string) string {
	return s.prefix + TagPrefix + tag
}

// redisAdapter adapts a go-redis command surface to the plain Client
// interface. The zero value is not usable; construct via NewRedis.
type redisAdapter struct {
	cmd redis.Cmdable
}

func (r redisAdapter) Get(ctx context.Context, key string) (string, error) {
	v, err := r.cmd.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNotFound
	}
	return v, err
}

func (r redisAdapter) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return r.cmd.Set(ctx, key, value, ttl).Err()
}

func (r redisAdapter) SAdd(ctx context.Context, key string, members ...string) error {
	args := make([]interface{}, 0, len(members))
	for _, m := range members {
		args = append(args, m)
	}
	return r.cmd.SAdd(ctx, key, args...).Err()
}

func (r redisAdapter) SMembers(ctx context.Context, key string) ([]string, error) {
	return r.cmd.SMembers(ctx, key).Result()
}

func (r redisAdapter) TTL(ctx context.Context, key string) (time.Duration, error) {
	return r.cmd.TTL(ctx, key).Result()
}

func (r redisAdapter) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return r.cmd.Expire(ctx, key, ttl).Err()
}

func (r redisAdapter) Del(ctx context.Context, keys ...string) (int64, error) {
	return r.cmd.Del(ctx, keys...).Result()
}

func (r redisAdapter) Scan(ctx context.Context, cursor uint64, match string, count int64) ([]string, uint64, error) {
	return r.cmd.Scan(ctx, cursor, match, count).Result()
}
