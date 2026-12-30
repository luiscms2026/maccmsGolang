package authlimit

import (
	"context"
	"github.com/redis/go-redis/v9"
	"time"
)

type ValkeyCounter struct{ Client redis.Cmdable }

func (counter ValkeyCounter) IncrFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error) {
	return counter.Client.Eval(ctx, incrFixedWindowLua, []string{key}, int64(window/time.Second)).Int64()
}
func (counter ValkeyCounter) IncrOrReject(ctx context.Context, key string, limit int64, window time.Duration) (int64, bool, error) {
	count, err := counter.Client.Eval(ctx, v10LoginLimitLua, []string{key}, limit, int64(window/time.Second)).Int64()
	return count, count < 0, err
}
func (counter ValkeyCounter) Delete(ctx context.Context, key string) error {
	return counter.Client.Del(ctx, key).Err()
}
func (counter ValkeyCounter) Refund(ctx context.Context, key string) error {
	return counter.Client.Eval(ctx, refundFixedWindowLua, []string{key}).Err()
}
func (counter ValkeyCounter) TTL(ctx context.Context, key string) (time.Duration, error) {
	return counter.Client.TTL(ctx, key).Result()
}
