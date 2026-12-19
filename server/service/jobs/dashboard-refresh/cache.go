package dashboardrefresh

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache is the snapshot write boundary (Valkey in production). Set stores value
// under key with the given TTL; ttl == 0 means no expiry (the "last" snapshot).
// A Set error is fail-closed: the refresh must not report success while its
// snapshot was not written.
type Cache interface {
	Set(ctx context.Context, key, value string, ttl time.Duration) error
}

// ValkeyCache adapts Cache to a go-redis command surface (any *redis.Client,
// *redis.ClusterClient or redis.UniversalClient, i.e. global.GVA_REDIS).
// prefix is the project/environment key prefix applied uniformly to the
// snapshot keys (01-boundaries.md §4); an empty prefix yields the bare v11
// dashboard:* keys.
type ValkeyCache struct {
	cmd    redis.Cmdable
	prefix string
}

// NewValkeyCache returns a ValkeyCache over the given go-redis command surface.
func NewValkeyCache(cmd redis.Cmdable, prefix string) *ValkeyCache {
	return &ValkeyCache{cmd: cmd, prefix: prefix}
}

// errNilValkeyClient is returned when the adapted go-redis surface is nil (a
// missing dependency), so a mis-wired integrator fails closed instead of
// panicking on a nil Cmdable call.
var errNilValkeyClient = errors.New("dashboardrefresh: valkey cache: nil redis client")

// Set implements Cache: a single SET with the configured TTL (0 = no expiry).
func (v *ValkeyCache) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if v.cmd == nil {
		return errNilValkeyClient
	}
	return v.cmd.Set(ctx, v.prefix+key, value, ttl).Err()
}
