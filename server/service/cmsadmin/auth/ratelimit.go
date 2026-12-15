package auth

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RateLimiter 是固定窗口限流后端的最小边界（对齐 v11 AdminAuthService 的
// INCR_FIXED_WINDOW_LUA / REFUND_FIXED_WINDOW_LUA / DEL / TTL）。
type RateLimiter interface {
	// IncrFixedWindow 原子执行「INCR + 仅首次 EXPIRE」，返回新计数。
	IncrFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error)
	// Delete 删除指定 key（账号维度登录成功后整体清零）。
	Delete(ctx context.Context, key string) error
	// Refund 原子退还 1 次计数（key 存在且值 > 0 才 DECR，不改 TTL）。
	Refund(ctx context.Context, key string) error
	// TTL 返回 key 的剩余存活时间；key 不存在时返回 0。
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// MemoryRateLimiter 是 RateLimiter 的内存实现（单机替身），带 TTL 淘汰，仅用于
// 测试与本地开发；跨进程不共享，不得用于真实限流。
type MemoryRateLimiter struct {
	mu sync.Mutex
	m  map[string]*memoryWindow
}

type memoryWindow struct {
	count int64
	exp   time.Time // 零值表示不过期（不应出现，仅防御）
}

// NewMemoryRateLimiter 构造空的内存限流后端。
func NewMemoryRateLimiter() *MemoryRateLimiter {
	return &MemoryRateLimiter{m: make(map[string]*memoryWindow)}
}

// IncrFixedWindow 实现 RateLimiter。
func (m *MemoryRateLimiter) IncrFixedWindow(_ context.Context, key string, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	w, ok := m.m[key]
	if !ok || (!w.exp.IsZero() && now.After(w.exp)) {
		w = &memoryWindow{}
		if window > 0 {
			w.exp = now.Add(window)
		}
		m.m[key] = w
	}
	w.count++
	return w.count, nil
}

// Delete 实现 RateLimiter。
func (m *MemoryRateLimiter) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, key)
	return nil
}

// Refund 实现 RateLimiter：key 存在且值 > 0 才 DECR，不改 TTL，不创建 key。
func (m *MemoryRateLimiter) Refund(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, ok := m.m[key]; ok && w.count > 0 {
		w.count--
	}
	return nil
}

// TTL 实现 RateLimiter。
func (m *MemoryRateLimiter) TTL(_ context.Context, key string) (time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.m[key]
	if !ok {
		return 0, nil
	}
	if w.exp.IsZero() {
		return 0, nil
	}
	remaining := time.Until(w.exp)
	if remaining < 0 {
		return 0, nil
	}
	return remaining, nil
}

// Get 返回 key 当前计数（0 表示不存在或已过期），供测试与诊断使用。
func (m *MemoryRateLimiter) Get(key string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.m[key]
	if !ok {
		return 0
	}
	if !w.exp.IsZero() && time.Now().After(w.exp) {
		return 0
	}
	return w.count
}

// 与 v11 AdminAuthService 同口径的 Lua 脚本。
const (
	// incrFixedWindowLua：INCR，若本次是本窗口第一次（返回 1）才 EXPIRE。
	incrFixedWindowLua = `local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count`

	// refundFixedWindowLua：key 存在且值 > 0 才 DECR，不改 TTL、不创建 key。
	refundFixedWindowLua = `local value = redis.call('GET', KEYS[1])
if value and tonumber(value) > 0 then
  redis.call('DECR', KEYS[1])
end
return 0`
)

// RedisRateLimiter 是 RateLimiter 的 Valkey 实现，直接复用 v11 的 Lua 脚本语义。
// client 由接线方注入（如 global.GVA_REDIS），prefix 为缓存 key 前缀。
type RedisRateLimiter struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisRateLimiter 构造 Valkey 限流后端。
func NewRedisRateLimiter(client redis.UniversalClient, prefix string) *RedisRateLimiter {
	return &RedisRateLimiter{client: client, prefix: prefix}
}

func (r *RedisRateLimiter) key(k string) string { return r.prefix + k }

// IncrFixedWindow 实现 RateLimiter。
func (r *RedisRateLimiter) IncrFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error) {
	res, err := r.client.Eval(ctx, incrFixedWindowLua, []string{r.key(key)}, int64(window/time.Second)).Result()
	if err != nil {
		return 0, err
	}
	n, ok := res.(int64)
	if !ok {
		return 0, errors.New("auth: valkey INCR fixed window returned non-integer")
	}
	return n, nil
}

// Delete 实现 RateLimiter。
func (r *RedisRateLimiter) Delete(ctx context.Context, key string) error {
	return r.client.Del(ctx, r.key(key)).Err()
}

// Refund 实现 RateLimiter。
func (r *RedisRateLimiter) Refund(ctx context.Context, key string) error {
	_, err := r.client.Eval(ctx, refundFixedWindowLua, []string{r.key(key)}).Result()
	return err
}

// TTL 实现 RateLimiter。
func (r *RedisRateLimiter) TTL(ctx context.Context, key string) (time.Duration, error) {
	d, err := r.client.TTL(ctx, r.key(key)).Result()
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, nil // key 不存在或不过期
	}
	return d, nil
}
