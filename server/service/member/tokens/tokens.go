// Package tokens implements the D08 member token storage contract: the
// Valkey-backed opaque token store v11 keeps in UserAuthService under the
// `auth:user:` prefix (docs/reference/domains/08-member.md §D). It owns exactly
// the storage half of login/registration token handling, and nothing else.
//
// The contract is:
//
//   - token key `auth:user:<sha256(token)>` -> user_id, TTL 7200s
//     (v11 UserAuthService::tokenKey / TOKEN_TTL);
//   - sliding renewal: every successful Get refreshes both the token key and
//     the reverse-index TTL (v11 findUserByToken), so an actively used token
//     does not die mid-session and the reverse index never outlives... never
//     *underlives* a still-active token;
//   - reverse index `auth:user:idx:<user_id>` (a Valkey Set) holds the sha256
//     hash of every token currently issued to that user (v11 tokenIndexKey);
//   - InvalidateAllTokens removes every token of a user atomically via one Lua
//     EVAL (v11 INVALIDATE_ALL_TOKENS_LUA).
//
// This package delivers the contract surface (Store), the key builders, the
// Lua script source and the in-memory synthetic double (MemoryStore) plus the
// shared contract tests. The real Valkey adapter is wired by the integrator
// and must satisfy the same Store interface and pass the same contract tests;
// exporting the exact key spellings and Lua here means the integrator's
// adapter and Lua wiring use the v11 forms verbatim rather than a re-derivation.
//
// This is a storage-only slice: it does not generate tokens, load the user row,
// check user.status, or issue JWTs — those belong to the auth slice (待联调).
// It is also independent of the admin identity store
// (server/service/cmsadmin/identity): the admin side revokes JWTs via
// jwt_blacklists, the member side revokes opaque Valkey keys by deleting them.
package tokens

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"
)

const (
	// TokenTTL is v11 UserAuthService::TOKEN_TTL: 7200 seconds.
	TokenTTL = 7200 * time.Second

	// TokenKeyPrefix is the logical token-key prefix (v11 tokenKey()):
	// `auth:user:`. The Valkey adapter prepends the global cache prefix (e.g.
	// `cmsai:`) when it builds the physical key; the logical key is this prefix
	// directly followed by TokenHash(token).
	TokenKeyPrefix = "auth:user:"

	// IndexKeyPrefix is the logical reverse-index key prefix (v11
	// tokenIndexKey()): `auth:user:idx:`, directly followed by the user id.
	IndexKeyPrefix = "auth:user:idx:"
)

// ErrEmptyToken and ErrEmptyUserID are programmer errors: the storage contract
// rejects an empty token or a zero user id before touching any key. They mirror
// the sibling member slices' fail-fast input checks.
var (
	ErrEmptyToken  = errors.New("member/tokens: token is empty")
	ErrEmptyUserID = errors.New("member/tokens: user id is zero")
)

// InvalidateAllTokensLua is v11 INVALIDATE_ALL_TOKENS_LUA, verbatim. It reads
// every hash member of the index set, DELetes each reconstructed token key,
// DELetes the index set itself, and returns the member count — all inside one
// EVAL, so no other client observes the half-revoked intermediate state
// (Redis executes a Lua script to completion without interleaving commands).
//
// KEYS[1] = the physical index-set key (cache prefix already applied).
// ARGV[1] = the physical token-key prefix (cache prefix already applied), so
// `ARGV[1] .. hash` reconstructs the same token key TokenKey builds.
const InvalidateAllTokensLua = `
local hashes = redis.call('SMEMBERS', KEYS[1])
for _, hash in ipairs(hashes) do
    redis.call('DEL', ARGV[1] .. hash)
end
redis.call('DEL', KEYS[1])
return #hashes
`

// TokenHash returns the lowercase sha256 hex digest of token (64 hex chars).
// It is the value embedded in the token key and used as the reverse-index
// member, matching v11 hash('sha256', $token).
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TokenKey returns the logical token key `auth:user:<sha256(token)>`
// (v11 UserAuthService::tokenKey).
func TokenKey(token string) string {
	return TokenKeyPrefix + TokenHash(token)
}

// IndexKey returns the logical reverse-index key `auth:user:idx:<user_id>`
// (v11 UserAuthService::tokenIndexKey).
func IndexKey(userID uint32) string {
	return IndexKeyPrefix + strconv.FormatUint(uint64(userID), 10)
}

// Store is the token storage contract. A Valkey adapter implements it in
// production (wired by the integrator); MemoryStore is the in-memory synthetic
// double for tests and local development. Every method must be safe for
// concurrent use.
type Store interface {
	// Set stores token -> userID with the contract TTL and registers the token
	// hash in userID's reverse index, mirroring v11 issueToken + addToTokenIndex
	// (including the stale-member prune and the index-TTL refresh).
	Set(ctx context.Context, token string, userID uint32) error

	// Get resolves token to userID. A hit refreshes both the token key and the
	// reverse-index TTL (sliding renewal, v11 findUserByToken's storage half);
	// a miss (token absent or expired) returns ok=false. It must never recreate
	// a deleted/expired key (EXPIRE on a missing key is a no-op, unlike SET).
	Get(ctx context.Context, token string) (userID uint32, ok bool, err error)

	// Remove deletes a single token and un-registers it from its owner's index
	// (v11 logout). An absent or expired token is a no-op: it must neither
	// error nor resurrect a key.
	Remove(ctx context.Context, token string) error

	// InvalidateAllTokens atomically deletes every token of userID plus the
	// reverse index and returns the number of index members removed (v11
	// invalidateAllTokens; the Lua count includes stale members whose DEL was a
	// no-op). It is idempotent: a second call returns 0.
	InvalidateAllTokens(ctx context.Context, userID uint32) (int, error)

	// TTL reports the remaining time-to-live of the token key: > 0 while the
	// token is alive, 0 when it is absent or expired. It is the contract-testing
	// and observability hook; a Valkey adapter should use PTTL (millisecond
	// precision) so the sliding-renewal assertion stays meaningful.
	TTL(ctx context.Context, token string) (time.Duration, error)
}
