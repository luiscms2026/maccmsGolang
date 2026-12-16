package suggestflow

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// rateKeyPrefix is a fixed runtime-signal key, deliberately not routed through
// the domain CacheKey scheme: the counter's life is "one fixed window", so it
// must not be invalidated with the content domain. The project/environment/site
// prefix is applied by the Store adapter (see RedisRateStore), like the guard
// and singleflight packages.
const rateKeyPrefix = "search-suggest-rate:"

// rateLua is the Valkey Lua script ported verbatim from v11
// SearchService::consumeSuggestRate (app/common/service/SearchService.php:430):
// INCR the key; on the first increment arm a TTL of windowSec+1 seconds; return
// the post-increment count. The single script makes the count+expire atomic.
const rateLua = `local n = redis.call('INCR', KEYS[1]); if n == 1 then redis.call('EXPIRE', KEYS[1], ARGV[1]) end; return n`

// RateStore is the Valkey boundary for the suggest (IP, visitor) fixed-window
// rate limit. The production adapter wraps redis.UniversalClient (see
// RedisRateStore); tests use an in-memory implementation that reproduces the
// Lua semantics with TTL expiry.
type RateStore interface {
	// Incr atomically increments key, arming key's TTL to ttlSeconds on the
	// first increment, and returns the post-increment count (v11 rateLua).
	Incr(ctx context.Context, key string, ttlSeconds int64) (int64, error)
}

// rateKey builds the fixed-window counter key (v11 consumeSuggestRate):
// `search-suggest-rate:<md5(ip|visitor|bucket)>`, where visitor is the visitor
// id or the literal "guest", and bucket is the Unix second divided by the window
// (epoch-aligned fixed window). The md5 hash keeps arbitrary visitor ids and IP
// literals out of the key name space.
func rateKey(ip, visitorID string, windowSec int64, now time.Time) string {
	id := visitorID
	if id == "" {
		id = "guest"
	}
	bucket := now.Unix() / windowSec
	raw := ip + "|" + id + "|" + strconv.FormatInt(bucket, 10)
	return rateKeyPrefix + md5Hex(raw)
}

// md5Hex returns the 32-char lowercase hex md5 of s (v11 md5()).
func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// RedisRateStore adapts a go-redis client to the RateStore interface. It is the
// production Valkey wiring for the suggest rate limit; the integrator constructs
// it over the shared client (e.g. global.GVA_REDIS) with the
// project/environment/site key prefix.
type RedisRateStore struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisRateStore returns a RateStore backed by client. prefix is prepended to
// every key (the project/environment/site namespace).
func NewRedisRateStore(client redis.UniversalClient, prefix string) *RedisRateStore {
	return &RedisRateStore{client: client, prefix: prefix}
}

// Incr implements RateStore by running rateLua through go-redis and decoding the
// integer result.
func (r *RedisRateStore) Incr(ctx context.Context, key string, ttlSeconds int64) (int64, error) {
	res, err := r.client.Eval(ctx, rateLua, []string{r.prefix + key}, ttlSeconds).Result()
	if err != nil {
		return 0, err
	}
	return decodeInt(res)
}

// decodeInt converts a Lua integer result (int64/float64/int) into int64.
func decodeInt(res any) (int64, error) {
	switch n := res.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case float64:
		return int64(n), nil
	default:
		return 0, &rateDecodeError{got: res}
	}
}

// rateDecodeError reports a malformed Valkey EVAL result.
type rateDecodeError struct{ got any }

func (e *rateDecodeError) Error() string {
	return fmt.Sprintf("suggestflow: valkey eval returned non-integer result (%T)", e.got)
}
