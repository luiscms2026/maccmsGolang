package identity

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/songzhibin97/gkit/cache/local_cache"
)

// tokenIndexKeyPrefix 是反向索引集合 key 前缀，对齐 v11 AdminAuthService::tokenIndexKey()
// （auth:admin:idx:<admin_id>）。Set 成员为已签发 token；跨节点共享，使任一节点改密
// 都能一次性全量失效其它节点签发的 token。
const tokenIndexKeyPrefix = "auth:admin:idx:"

func tokenIndexKey(userID uint) string {
	return tokenIndexKeyPrefix + strconv.FormatUint(uint64(userID), 10)
}

// RedisIndex 是 TokenIndex 的生产实现：用 Redis Set(auth:admin:idx:<id>) 维护
// 「管理员 ID → 已签发 token」反向索引。Add 对应 v11 addToTokenIndex（SADD + 集合 key
// EXPIRE 跟随 token 有效期）；Delete 对应 invalidateAllTokens 末尾的 DEL 索引集合。
//
// 与 v11 的差异（已记录，待联调收口）：v11 集合存的是 sha256(token)，真实 token 存
// 在独立的 auth:admin:<sha256(token)> → admin_id 键上；Go 侧沿用 GVA 的
// jwt_blacklists 表做黑名单持久化，因此本集合直接存原始 token，使 Members 能取回
// 原 token 写入黑名单。这是当前「不改公共接线」前提下的最小适配。
type RedisIndex struct {
	client redis.Cmdable
}

// NewRedisIndex 以 go-redis 客户端构造 Redis Set 反向索引。
func NewRedisIndex(client redis.Cmdable) *RedisIndex {
	return &RedisIndex{client: client}
}

func (r *RedisIndex) Add(ctx context.Context, userID uint, token string, ttl time.Duration) error {
	key := tokenIndexKey(userID)
	if err := r.client.SAdd(ctx, key, token).Err(); err != nil {
		return err
	}
	if ttl > 0 {
		// 集合 key 的 TTL 跟随 token 有效期（对齐 v11 addToTokenIndex 的 expire）。
		return r.client.Expire(ctx, key, ttl).Err()
	}
	return nil
}

func (r *RedisIndex) Members(ctx context.Context, userID uint) ([]string, error) {
	members, err := r.client.SMembers(ctx, tokenIndexKey(userID)).Result()
	if err != nil {
		return nil, err
	}
	sort.Strings(members)
	return members, nil
}

func (r *RedisIndex) Delete(ctx context.Context, userID uint) error {
	return r.client.Del(ctx, tokenIndexKey(userID)).Err()
}

// BlackCache 是 RevocationCache 的生产实现：薄适配 GVA global.BlackCache
// （local_cache.Cache）。Set 用 SetDefault 写入，TTL 沿用 global.BlackCache 的
// 默认过期（JWT 有效期），与 GVA jwt_black_list.go 的用法一致。
type BlackCache struct {
	cache local_cache.Cache
}

// NewBlackCache 以 GVA global.BlackCache 为底层构造进程内撤销缓存适配器。
func NewBlackCache(cache local_cache.Cache) *BlackCache {
	return &BlackCache{cache: cache}
}

func (c *BlackCache) Set(token string) {
	c.cache.SetDefault(token, struct{}{})
}

func (c *BlackCache) Get(token string) bool {
	_, ok := c.cache.Get(token)
	return ok
}

// MapIndex 是 TokenIndex 的内存实现（测试替身，带 TTL 淘汰）。
// 生产路径请用 RedisIndex（Redis Set auth:admin:idx:<id>），见 token_index.go。
type MapIndex struct {
	mu  sync.Mutex
	idx map[uint]map[string]time.Time // userID -> token -> expireAt（零值表示不过期）
}

// NewMapIndex 构造空的内存反向索引（仅测试替身）。
func NewMapIndex() *MapIndex {
	return &MapIndex{idx: make(map[uint]map[string]time.Time)}
}

func (m *MapIndex) Add(_ context.Context, userID uint, token string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.idx[userID] == nil {
		m.idx[userID] = make(map[string]time.Time)
	}
	if ttl > 0 {
		m.idx[userID][token] = time.Now().Add(ttl)
	} else {
		m.idx[userID][token] = time.Time{}
	}
	return nil
}

func (m *MapIndex) Members(_ context.Context, userID uint) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	var out []string
	for token, exp := range m.idx[userID] {
		if !exp.IsZero() && now.After(exp) {
			continue
		}
		out = append(out, token)
	}
	sort.Strings(out)
	return out, nil
}

func (m *MapIndex) Delete(_ context.Context, userID uint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.idx, userID)
	return nil
}

// MapCache 是 RevocationCache 的内存实现（测试替身）。
// 生产路径请用 BlackCache（适配 GVA global.BlackCache）。
type MapCache struct {
	mu sync.Mutex
	m  map[string]struct{}
}

// NewMapCache 构造空的内存撤销缓存（仅测试替身）。
func NewMapCache() *MapCache {
	return &MapCache{m: make(map[string]struct{})}
}

func (c *MapCache) Set(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[token] = struct{}{}
}

func (c *MapCache) Get(token string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.m[token]
	return ok
}
