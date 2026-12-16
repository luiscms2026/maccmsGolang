// Valkey adapter for the chatroom Cache contract: the production mute-authority
// boundary that answers "is this member muted right now" solely from the TTL
// key `chatroom:mute:<user_id>` (v11 ChatroomService::isMuted / muteKey).
//
// The three commands map 1:1 to v11:
//
//   - IsMuted  → EXISTS chatroom:mute:<uid> (v11 `get(...) !== null`);
//   - SetMute  → SET chatroom:mute:<uid> 1 EX <ttlSec> (v11
//     `set(muteKey, '1', minutes*60)`);
//   - DeleteMute → DEL chatroom:mute:<uid> (v11 `delete(muteKey)`).
//
// The TTL key — not the chat_mute table — is the runtime authority; the table
// is only the append-only audit ledger (see store.go). A Valkey failure is
// fail-closed, never a guess: IsMuted returns a non-nil error (not "not
// muted") so Service.Send fails rather than letting a possibly-muted member
// through when the authority is unavailable — the task's "fail 不 guess"
// requirement. SetMute/DeleteMute also surface their failures so Mute/Unmute
// do not falsely report success.
//
// The command surface is deliberately narrow (EXISTS / SET / DEL): no FLUSH, no
// SCAN, no key enumeration — the authority can only read one mute key, set it
// with a TTL, or delete it.
package chatroom

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// muteValkeyClient is the narrow Valkey command surface the mute authority
// needs, expressed in plain Go types so the real go-redis client and test fakes
// are interchangeable.
type muteValkeyClient interface {
	Exists(ctx context.Context, key string) (bool, error)
	Set(ctx context.Context, key string, value any, ttl time.Duration) error
	Del(ctx context.Context, key string) error
}

// MuteCache is the production Cache adapter: the Valkey TTL-key authority for
// "is muted right now". A nil client fails closed on every method.
type MuteCache struct {
	client muteValkeyClient
}

// NewMuteCache returns a MuteCache over the given client.
func NewMuteCache(client muteValkeyClient) *MuteCache {
	return &MuteCache{client: client}
}

// NewMuteCacheFromRedis returns a MuteCache backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient).
// It is the production wiring the integrator passes into Service.New.
func NewMuteCacheFromRedis(cmd redis.Cmdable) *MuteCache {
	return NewMuteCache(redisMuteClient{cmd: cmd})
}

// Compile-time assertion that MuteCache satisfies Cache.
var _ Cache = (*MuteCache)(nil)

// errNilMuteClient is returned when the Valkey command surface is nil (a
// missing dependency), so a mis-wired integrator fails closed at call time
// instead of panicking on a nil go-redis Cmdable.
var errNilMuteClient = errors.New("chatroom: mute authority: nil valkey client")

// IsMuted implements Cache: EXISTS chatroom:mute:<uid>. A non-nil error —
// including a nil client or an unreachable instance — is returned to Send,
// which fails rather than guessing the member is not muted.
func (c *MuteCache) IsMuted(ctx context.Context, userID int64) (bool, error) {
	if c.client == nil {
		return false, errNilMuteClient
	}
	muted, err := c.client.Exists(ctx, MuteKey(userID))
	if err != nil {
		return false, fmt.Errorf("chatroom: mute authority exists %s: %w", MuteKey(userID), err)
	}
	return muted, nil
}

// SetMute implements Cache: SET chatroom:mute:<uid> 1 EX ttlSec. A non-positive
// ttlSec would mint a persistent key (an un-expiring mute), so it is rejected
// rather than silently creating a mute that never lapses.
func (c *MuteCache) SetMute(ctx context.Context, userID int64, ttlSec int) error {
	if c.client == nil {
		return errNilMuteClient
	}
	if ttlSec <= 0 {
		return fmt.Errorf("chatroom: mute authority set %s: non-positive ttl %d", MuteKey(userID), ttlSec)
	}
	if err := c.client.Set(ctx, MuteKey(userID), "1", time.Duration(ttlSec)*time.Second); err != nil {
		return fmt.Errorf("chatroom: mute authority set %s: %w", MuteKey(userID), err)
	}
	return nil
}

// DeleteMute implements Cache: DEL chatroom:mute:<uid>. Deleting a missing key
// is a no-op (v11 DEL), so repeated unmute is idempotent.
func (c *MuteCache) DeleteMute(ctx context.Context, userID int64) error {
	if c.client == nil {
		return errNilMuteClient
	}
	if err := c.client.Del(ctx, MuteKey(userID)); err != nil {
		return fmt.Errorf("chatroom: mute authority del %s: %w", MuteKey(userID), err)
	}
	return nil
}

// redisMuteClient adapts a go-redis command surface to the plain
// muteValkeyClient interface. The zero value is not usable; construct via
// NewMuteCacheFromRedis.
type redisMuteClient struct {
	cmd redis.Cmdable
}

func (r redisMuteClient) Exists(ctx context.Context, key string) (bool, error) {
	if r.cmd == nil {
		return false, errNilMuteClient
	}
	n, err := r.cmd.Exists(ctx, key).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r redisMuteClient) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if r.cmd == nil {
		return errNilMuteClient
	}
	return r.cmd.Set(ctx, key, value, ttl).Err()
}

func (r redisMuteClient) Del(ctx context.Context, key string) error {
	if r.cmd == nil {
		return errNilMuteClient
	}
	return r.cmd.Del(ctx, key).Err()
}
