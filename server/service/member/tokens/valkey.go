// Package-level Valkey (go-redis) production adapter for the tokens.Store
// contract. It is the storage half of v11 UserAuthService's token handling
// against a real shared Valkey instance, replacing MemoryStore (which is
// process-local and must not persist real data).
//
// The adapter reproduces the exact v11 Valkey semantics (UserAuthService.php
// tokenKey / tokenIndexKey / issueToken / addToTokenIndex / findUserByToken /
// invalidateAllTokens):
//
//   - token key `auth:user:<sha256(token)>` -> user_id, TTL 7200s, written
//     before the reverse index is touched (issueToken order);
//   - reverse index `auth:user:idx:<user_id>` is a Set of the sha256 hashes of
//     every live token; on Set, stale members whose token key has lapsed are
//     pruned with an EXISTS sweep before SADD, and the set TTL is refreshed
//     (addToTokenIndex);
//   - Get applies sliding renewal via EXPIRE (never SET) to both the token key
//     and, while it is still live, the reverse-index set — EXPIRE on a missing
//     key is a no-op, so a lapsed index is never resurrected (7B P1 fix);
//   - InvalidateAllTokens runs the exported InvalidateAllTokensLua verbatim in
//     one EVAL: SMEMBERS the index set, DEL each reconstructed token key, DEL
//     the set itself, return the member count — atomic across processes.
//
// Every logical key (and the Lua ARGV[1] token-key prefix) is prefixed with the
// store-level physical prefix (v11's framework-level `cmsai:`) via physicalKey.
package tokens

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// errKeyNotFound is returned by the valkeyClient Get adapter when the key is
// absent (go-redis redis.Nil). The Store maps it to a miss and never surfaces
// it to callers.
var errKeyNotFound = errors.New("member/tokens: valkey key not found")

// valkeyClient is the minimal Valkey command surface the adapter needs,
// expressed in plain Go types so the real go-redis client and test doubles are
// interchangeable. Deliberately absent: any flush/db command — the adapter can
// never clear the whole instance.
type valkeyClient interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Expire(ctx context.Context, key string, ttl time.Duration) error
	Exists(ctx context.Context, keys ...string) (int64, error)
	Del(ctx context.Context, keys ...string) (int64, error)
	SAdd(ctx context.Context, key string, members ...string) error
	SMembers(ctx context.Context, key string) ([]string, error)
	SRem(ctx context.Context, key string, members ...string) error
	PTTL(ctx context.Context, key string) (time.Duration, error)
	Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error)
}

// ValkeyStore is the production Store adapter: it persists member auth tokens
// to a standalone Valkey under the v11 `auth:user:` / `auth:user:idx:` keys
// with the store-level physical key prefix, the contract TokenTTL, sliding
// renewal and Lua-atomic revocation. It satisfies Store and passes the same
// RunContractTests as MemoryStore.
type ValkeyStore struct {
	client valkeyClient
	prefix string
}

// NewValkeyStore returns a ValkeyStore over the given client. prefix is the
// store-level physical key prefix prepended to every logical key (v11's
// framework-level `cmsai:`); an empty prefix means physical keys equal logical
// keys. The TTL is fixed at the contract TokenTTL (7200s).
func NewValkeyStore(client valkeyClient, prefix string) *ValkeyStore {
	return &ValkeyStore{client: client, prefix: prefix}
}

// NewValkeyStoreFromRedis returns a ValkeyStore backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient,
// which all implement redis.Cmdable including EVAL). It is the production
// constructor the integrator wires over the shared client (e.g.
// global.GVA_REDIS) with the project/environment prefix `cmsai:`.
func NewValkeyStoreFromRedis(cmd redis.Cmdable, prefix string) *ValkeyStore {
	return NewValkeyStore(redisClient{cmd: cmd}, prefix)
}

// physicalKey applies the store-level prefix to a logical key (v11 getCacheKey).
func (v *ValkeyStore) physicalKey(key string) string {
	return v.prefix + key
}

// tokenKey returns the physical token key for token.
func (v *ValkeyStore) tokenKey(token string) string {
	return v.physicalKey(TokenKey(token))
}

// indexKey returns the physical reverse-index key for userID.
func (v *ValkeyStore) indexKey(userID uint32) string {
	return v.physicalKey(IndexKey(userID))
}

// Set implements Store (v11 issueToken + addToTokenIndex): write the token key
// first, then prune stale members of the user's index with an EXISTS sweep,
// SADD this token's hash and refresh the index TTL.
func (v *ValkeyStore) Set(ctx context.Context, token string, userID uint32) error {
	if token == "" {
		return ErrEmptyToken
	}
	if userID == 0 {
		return ErrEmptyUserID
	}
	if v.client == nil {
		return fmt.Errorf("member/tokens: valkey store: nil client")
	}

	hash := TokenHash(token)
	tKey := v.tokenKey(token)
	iKey := v.indexKey(userID)

	// 1. token key first (v11 set(tokenKey, userID, TTL)).
	if err := v.client.Set(ctx, tKey, strconv.FormatUint(uint64(userID), 10), TokenTTL); err != nil {
		return fmt.Errorf("member/tokens: set token: %w", err)
	}

	// 2. reverse index (v11 addToTokenIndex): read live members, prune those
	// whose token key no longer exists (EXISTS sweep), SADD, then EXPIRE.
	existing, err := v.client.SMembers(ctx, iKey)
	if err != nil {
		return fmt.Errorf("member/tokens: set index read: %w", err)
	}
	for _, h := range existing {
		n, err := v.client.Exists(ctx, v.physicalKey(TokenKeyPrefix+h))
		if err != nil {
			return fmt.Errorf("member/tokens: set index prune: %w", err)
		}
		if n == 0 {
			if err := v.client.SRem(ctx, iKey, h); err != nil {
				return fmt.Errorf("member/tokens: set index prune: %w", err)
			}
		}
	}
	if err := v.client.SAdd(ctx, iKey, hash); err != nil {
		return fmt.Errorf("member/tokens: set index add: %w", err)
	}
	if err := v.client.Expire(ctx, iKey, TokenTTL); err != nil {
		return fmt.Errorf("member/tokens: set index expire: %w", err)
	}
	return nil
}

// Get implements Store (v11 findUserByToken storage half). A hit renews the
// token key and, while its index set is still live, the index TTL via EXPIRE
// (never SET); a miss never recreates a key.
func (v *ValkeyStore) Get(ctx context.Context, token string) (uint32, bool, error) {
	if token == "" {
		return 0, false, ErrEmptyToken
	}
	if v.client == nil {
		return 0, false, fmt.Errorf("member/tokens: valkey store: nil client")
	}

	tKey := v.tokenKey(token)
	raw, err := v.client.Get(ctx, tKey)
	if errors.Is(err, errKeyNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("member/tokens: get token: %w", err)
	}
	id, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, false, fmt.Errorf("member/tokens: get token: bad value %q: %w", raw, err)
	}
	userID := uint32(id)

	// Sliding renewal of the token key (EXPIRE; never SET).
	if err := v.client.Expire(ctx, tKey, TokenTTL); err != nil {
		return 0, false, fmt.Errorf("member/tokens: get token renew: %w", err)
	}
	// 7B P1 fix: the index TTL follows the token's sliding renewal, but EXPIRE
	// on a missing/lapsed key is a no-op and must not resurrect it.
	if err := v.client.Expire(ctx, v.indexKey(userID), TokenTTL); err != nil {
		return 0, false, fmt.Errorf("member/tokens: get index renew: %w", err)
	}
	return userID, true, nil
}

// Remove implements Store (v11 logout): read the token key, delete it, then
// SREM the hash from its owner's live index. Absent/expired tokens are no-ops.
func (v *ValkeyStore) Remove(ctx context.Context, token string) error {
	if token == "" {
		return ErrEmptyToken
	}
	if v.client == nil {
		return fmt.Errorf("member/tokens: valkey store: nil client")
	}

	tKey := v.tokenKey(token)
	raw, err := v.client.Get(ctx, tKey)
	if errors.Is(err, errKeyNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("member/tokens: remove read: %w", err)
	}
	userID, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return fmt.Errorf("member/tokens: remove: bad value %q: %w", raw, err)
	}

	if _, err := v.client.Del(ctx, tKey); err != nil {
		return fmt.Errorf("member/tokens: remove del: %w", err)
	}
	// SREM only against a still-live index set (SREM on a missing key is a no-op).
	if err := v.client.SRem(ctx, v.indexKey(uint32(userID)), TokenHash(token)); err != nil {
		return fmt.Errorf("member/tokens: remove index: %w", err)
	}
	return nil
}

// InvalidateAllTokens implements Store (v11 invalidateAllTokens): one EVAL of
// the exported InvalidateAllTokensLua reads the live index set, DELs every
// reconstructed token key, DELs the set itself and returns the member count.
// KEYS[1] is the physical index-set key; ARGV[1] is the physical token-key
// prefix so `ARGV[1] .. hash` reconstructs the same physical key TokenKey
// builds. It is idempotent: a second call SMEMBERS an absent set and returns 0.
func (v *ValkeyStore) InvalidateAllTokens(ctx context.Context, userID uint32) (int, error) {
	if userID == 0 {
		return 0, ErrEmptyUserID
	}
	if v.client == nil {
		return 0, fmt.Errorf("member/tokens: valkey store: nil client")
	}

	n, err := v.client.Eval(ctx, InvalidateAllTokensLua,
		[]string{v.indexKey(userID)},
		v.physicalKey(TokenKeyPrefix))
	if err != nil {
		return 0, fmt.Errorf("member/tokens: invalidate all: %w", err)
	}
	return int(n), nil
}

// TTL implements Store. It reports the remaining time-to-live of the token key
// via PTTL (millisecond precision): > 0 while alive, 0 when absent or expired
// (or persistent, which the adapter never writes).
func (v *ValkeyStore) TTL(ctx context.Context, token string) (time.Duration, error) {
	if token == "" {
		return 0, ErrEmptyToken
	}
	if v.client == nil {
		return 0, fmt.Errorf("member/tokens: valkey store: nil client")
	}
	d, err := v.client.PTTL(ctx, v.tokenKey(token))
	if err != nil {
		return 0, fmt.Errorf("member/tokens: ttl: %w", err)
	}
	if d <= 0 {
		return 0, nil
	}
	return d, nil
}

// redisClient adapts a go-redis command surface to the plain valkeyClient
// interface. The zero value is not usable; construct via
// NewValkeyStoreFromRedis.
type redisClient struct {
	cmd redis.Cmdable
}

func (r redisClient) Get(ctx context.Context, key string) (string, error) {
	v, err := r.cmd.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", errKeyNotFound
	}
	return v, err
}

func (r redisClient) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return r.cmd.Set(ctx, key, value, ttl).Err()
}

func (r redisClient) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return r.cmd.Expire(ctx, key, ttl).Err()
}

func (r redisClient) Exists(ctx context.Context, keys ...string) (int64, error) {
	return r.cmd.Exists(ctx, keys...).Result()
}

func (r redisClient) Del(ctx context.Context, keys ...string) (int64, error) {
	return r.cmd.Del(ctx, keys...).Result()
}

func (r redisClient) SAdd(ctx context.Context, key string, members ...string) error {
	args := make([]any, 0, len(members))
	for _, m := range members {
		args = append(args, m)
	}
	return r.cmd.SAdd(ctx, key, args...).Err()
}

func (r redisClient) SMembers(ctx context.Context, key string) ([]string, error) {
	return r.cmd.SMembers(ctx, key).Result()
}

func (r redisClient) SRem(ctx context.Context, key string, members ...string) error {
	args := make([]any, 0, len(members))
	for _, m := range members {
		args = append(args, m)
	}
	return r.cmd.SRem(ctx, key, args...).Err()
}

func (r redisClient) PTTL(ctx context.Context, key string) (time.Duration, error) {
	return r.cmd.PTTL(ctx, key).Result()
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
			return 0, fmt.Errorf("member/tokens: eval returned non-integer %q", n)
		}
		return v, nil
	default:
		return 0, fmt.Errorf("member/tokens: eval returned %T (%v), want integer", res, res)
	}
}
