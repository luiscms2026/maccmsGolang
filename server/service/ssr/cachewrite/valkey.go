// Valkey adapter for the cachewrite.Store interface (缓存版本契约): the
// production persistence boundary that lands a page-cache entry into a
// standalone Valkey with an atomic version compare-and-set.
//
// The contract it fulfils (defined by the Store interface in store.go, and by
// the cachewrite.Service version re-check in cachewrite.go):
//
//   - the value written is exactly v11's {body, response_type} shape
//     (cache.md §4), so the read side replays body + response_type without
//     ever seeing the write-side version;
//   - the version is kept out of the value, in a companion marker key derived
//     from the value key (valueKey + ":v"), so a delayed old-version backfill
//     can never overwrite a newer render — the EVAL compares the marker and
//     writes value + marker in one atomic step (版本过旧不得覆盖);
//   - a Valkey failure (EVAL error, unreachable instance) is returned to the
//     caller as an error; cachewrite.Service.Write turns that into
//     ReasonStoreFailure and still returns the already-rendered response, so a
//     failed backfill never surfaces as a 500 (写失败不影响页面);
//   - the marker shares the value's TTL, so both expire together. PurgeAll's
//     SCAN over cmsai:page:* clears markers alongside values. InvalidateTag
//     only DELs the value keys it indexed; a marker left behind is harmless
//     because a tag invalidation is always driven by a content commit that
//     also advances the tag version, so the next backfill carries a strictly
//     higher version and the CAS admits it.
//
// Tag registration mirrors v11 PageCacheService::registerTags() and the
// sibling cachestore package (cachestore.TagPrefix, cachestore.TagSetTTLBuffer):
// each payload tag becomes an SADD into cmsai:pagetag:{tag}, and the set TTL
// is extended to page TTL + 60s, never shortened. It is best-effort: a tag
// failure never fails the value write and never blocks the response.
package cachewrite

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/redis/go-redis/v9"
)

// versionKeySuffix is appended to a page-cache value key to derive its version
// marker key. It is a suffix rather than a separate namespace so that
// cachestore.PurgeAll's SCAN over cmsai:page:* clears markers together with
// values, and so the marker and value unambiguously belong to one entry.
const versionKeySuffix = ":v"

// cacheValue is the Valkey page-cache value shape, mirroring v11's
// {body, response_type} (cache.md §4). The write-side version is deliberately
// absent from the value; it lives in the companion marker key so the read side
// never has to know about the CAS.
type cacheValue struct {
	Body         string `json:"body"`
	ResponseType string `json:"response_type"`
}

// encodeValue serializes a Payload to the v11 {body, response_type} JSON value.
// Marshal cannot fail for a struct of two strings, but the error is propagated
// so a future field change is caught loudly rather than silently dropping the
// write.
func encodeValue(p Payload) (string, error) {
	b, err := json.Marshal(cacheValue{Body: string(p.Body), ResponseType: p.ResponseType})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// casScript atomically writes only when the stored version is strictly lower
// than the incoming version (or the marker is absent). It writes the value and
// the marker with the same TTL in one EVAL, so even two concurrent backfills of
// different versions settle on the highest one — a delayed old-version backfill
// can never overwrite a newer render.
//
// KEYS[1] = value key, KEYS[2] = version marker key
// ARGV[1] = incoming version, ARGV[2] = serialized value, ARGV[3] = TTL seconds
// (0 means "no expiry", mirroring cachestore.Put's ttl <= 0 handling)
//
// Returns 1 when written, 0 when skipped (stored version >= incoming).
const casScript = `
local cur = redis.call('GET', KEYS[2])
if cur then
  local n = tonumber(cur)
  if n and n >= tonumber(ARGV[1]) then
    return 0
  end
end
if tonumber(ARGV[3]) > 0 then
  redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
  redis.call('SET', KEYS[2], ARGV[1], 'EX', ARGV[3])
else
  redis.call('SET', KEYS[1], ARGV[2])
  redis.call('SET', KEYS[2], ARGV[1])
end
return 1
`

// valkeyClient is the narrow Valkey command surface the CAS store needs,
// expressed in plain Go types so the real go-redis client and test fakes are
// interchangeable. It exposes only EVAL (the atomic CAS) and SADD/TTL/EXPIRE
// (best-effort tag registration). There is deliberately no GET of values back,
// no DEL and no flush command: the write path never reads entries back and can
// never clear the instance.
type valkeyClient interface {
	Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error)
	SAdd(ctx context.Context, key string, members ...string) error
	TTL(ctx context.Context, key string) (time.Duration, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
}

// ValkeyStore is the production Store adapter: it persists page-cache entries
// to a standalone Valkey with an atomic version compare-and-set. A nil client
// makes Put return an error (never a panic), which Service.Write reports as
// ReasonStoreFailure while still serving the rendered response.
type ValkeyStore struct {
	client valkeyClient
	prefix string
}

// NewValkeyStore returns a ValkeyStore over the given client. prefix is the
// store-level physical key prefix (project/environment isolation), applied
// uniformly to value keys, version markers and tag-set keys; it must match the
// prefix the read side (cachestore) uses for the same instance.
func NewValkeyStore(client valkeyClient, prefix string) *ValkeyStore {
	return &ValkeyStore{client: client, prefix: prefix}
}

// NewValkeyStoreFromRedis returns a ValkeyStore backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient).
func NewValkeyStoreFromRedis(cmd redis.Cmdable, prefix string) *ValkeyStore {
	return NewValkeyStore(redisClient{cmd: cmd}, prefix)
}

// Put implements Store. It atomically compares the stored version marker and
// writes only when the incoming version is strictly higher (or the key is
// absent); an older or equal version returns written=false with a nil error,
// and a Valkey failure returns written=false with a non-nil error — both are
// reported by Service.Write without failing the rendered response.
func (v *ValkeyStore) Put(ctx context.Context, key string, version Version, payload Payload, ttl time.Duration) (bool, error) {
	if v.client == nil {
		return false, fmt.Errorf("cachewrite: valkey store: nil client")
	}
	value, err := encodeValue(payload)
	if err != nil {
		return false, fmt.Errorf("cachewrite: valkey store: encode value: %w", err)
	}

	ttlSeconds := ttlSeconds(ttl)
	result, err := v.client.Eval(ctx, casScript,
		[]string{v.physicalKey(key), v.versionKey(key)},
		int64(version), value, ttlSeconds)
	if err != nil {
		return false, fmt.Errorf("cachewrite: valkey store: cas %q: %w", key, err)
	}
	if result == 0 {
		return false, nil
	}
	if result != 1 {
		return false, fmt.Errorf("cachewrite: valkey store: unexpected cas result %d for %q", result, key)
	}

	// The value is persisted; tag registration is best-effort and never
	// fails the write (mirroring v11 put()'s silent tag failure).
	v.registerTags(ctx, key, payload.Tags, ttl)
	return true, nil
}

// registerTags adds the logical key to each tag's member set and extends the
// set TTL to page TTL + TagSetTTLBuffer, never shortening it (v11
// registerTags). Failures are swallowed: the entry is already persisted, and a
// tag that cannot be registered simply loses event-driven invalidation until
// its own TTL expires.
func (v *ValkeyStore) registerTags(ctx context.Context, key string, tags []string, ttl time.Duration) {
	for _, tag := range tags {
		setKey := v.tagSetKey(tag)
		if v.client.SAdd(ctx, setKey, key) != nil {
			continue
		}
		desired := ttl + cachestore.TagSetTTLBuffer
		current, err := v.client.TTL(ctx, setKey)
		if err != nil {
			continue
		}
		// A negative TTL means the key is absent (-2) or persistent (-1);
		// both must be extended. Only extend when shorter than desired.
		if current < 0 || current < desired {
			_ = v.client.Expire(ctx, setKey, desired)
		}
	}
}

// physicalKey applies the store-level prefix to a logical key.
func (v *ValkeyStore) physicalKey(key string) string {
	return v.prefix + key
}

// versionKey derives the version marker key from the logical value key.
func (v *ValkeyStore) versionKey(key string) string {
	return v.prefix + key + versionKeySuffix
}

// tagSetKey returns the physical Valkey key of a tag's member set, matching
// cachestore's tagSetKey so invalidation by the read side finds the same sets.
func (v *ValkeyStore) tagSetKey(tag string) string {
	return v.prefix + cachestore.TagPrefix + tag
}

// ttlSeconds converts a TTL to whole seconds for the Lua script; a non-positive
// duration is 0 ("no expiry"), mirroring cachestore.Put's ttl <= 0 handling.
func ttlSeconds(ttl time.Duration) int64 {
	if ttl <= 0 {
		return 0
	}
	return int64(ttl / time.Second)
}

// redisClient adapts a go-redis command surface to the plain valkeyClient
// interface. The zero value is not usable; construct via NewValkeyStoreFromRedis.
type redisClient struct {
	cmd redis.Cmdable
}

func (r redisClient) Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error) {
	res, err := r.cmd.Eval(ctx, script, keys, args...).Result()
	if err != nil {
		return 0, err
	}
	switch n := res.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case string:
		v, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("cachewrite: eval returned non-integer %q", n)
		}
		return v, nil
	default:
		return 0, fmt.Errorf("cachewrite: eval returned %T (%v), want integer", res, res)
	}
}

func (r redisClient) SAdd(ctx context.Context, key string, members ...string) error {
	args := make([]any, 0, len(members))
	for _, m := range members {
		args = append(args, m)
	}
	return r.cmd.SAdd(ctx, key, args...).Err()
}

func (r redisClient) TTL(ctx context.Context, key string) (time.Duration, error) {
	return r.cmd.TTL(ctx, key).Result()
}

func (r redisClient) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return r.cmd.Expire(ctx, key, ttl).Err()
}
