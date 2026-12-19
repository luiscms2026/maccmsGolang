package vodpublishdue

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// lockTTL is the mutex TTL (v11 VodPublishService::LOCK_TTL_MS = 30000ms). The
// due-scan is bounded (at most MaxLimit rows) and always finishes well within
// this window; the lock is the naive SET NX PX + DEL of v11, not a token-guarded
// renewal (the conditional update, not the lock, is what guarantees each row is
// published once).
const lockTTL = 30 * time.Second

// lockKey is the raw (unprefixed) Valkey mutex key (v11
// VodPublishService::publishDue `lock:vod:publish-due`).
const lockKey = "lock:vod:publish-due"

// NewValkeyLock returns a Lock over a go-redis command surface using SET NX PX
// / DEL, the v11 cross-instance mutual exclusion. prefix is the
// project/environment key prefix (01-boundaries.md §4); an empty prefix yields
// the bare v11 key. A nil cmd fails closed on Acquire/Release (never a silent
// success).
func NewValkeyLock(cmd redis.Cmdable, prefix string) Lock {
	return valkeyLock{cmd: cmd, key: prefix + lockKey}
}

// valkeyLock adapts a go-redis command surface to Lock.
type valkeyLock struct {
	cmd redis.Cmdable
	key string
}

// Acquire implements Lock via SET key 1 NX PX lockTTL. A Redis error is a real
// infrastructure failure (fail closed); ok=false with no error means another
// instance holds the lock (caller returns 0, no work).
func (l valkeyLock) Acquire(ctx context.Context) (bool, error) {
	if l.cmd == nil {
		return false, errNilRedisClient
	}
	return l.cmd.SetNX(ctx, l.key, "1", lockTTL).Result()
}

// Release implements Lock via DEL key. A Redis error is a real failure; DEL of
// an already-expired key (0 keys) is a normal no-op, exactly as v11's
// `$handler->del($lockKey) === false` only treats a Redis error as a failure.
func (l valkeyLock) Release(ctx context.Context) error {
	if l.cmd == nil {
		return errNilRedisClient
	}
	return l.cmd.Del(ctx, l.key).Err()
}

var errNilRedisClient = errors.New("vod-publish-due: nil redis client")
